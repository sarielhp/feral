# frozen_string_literal: true

# tui_probe_live.rb -- resolve a --live test account for tools/tui_probe.
#
# tools/tui_probe requires this module and calls TuiProbeLive.prepare_live
# before starting anything. It reads the user's own config (never written
# or migrated), folds config.json's entry with accounts/<name>/account.json
# and the account's lists exactly as cfg_g's loader does, refuses any
# account whose account_type is not "test", and returns the account plus the
# bytes to copy into the private HOME: its OAuth token under the name
# mailops.TokenPath computes (current sanitizer first, legacy names as
# fallbacks, outlook's hashed names), and for gmail the credentials.json
# its backend needs beside the token. TokenPaths and the sanitizers are Go
# (mailops, cfg_g, cache/cachedir), so they are recomputed here.

require 'digest'
require 'json'

module TuiProbeLive
  SAFE_CHAR = /\A[A-Za-z0-9_-]\z/

  module_function

  # cfg_g.SanitizeLabelForCache (cache/cachedir.SanitizeName): keep
  # [A-Za-z0-9_-], escape every other rune as ~hex~, then lower-case.
  def sanitize_current(name)
    escaped = name.each_char.map { |ch| SAFE_CHAR.match?(ch) ? ch : "~#{ch.ord.to_s(16)}~" }.join
    escaped.downcase
  end

  # cfg_g.LegacySanitizeLabelForCache: every other rune flattened to '_'.
  def sanitize_legacy(name)
    flat = name.each_char.map { |ch| SAFE_CHAR.match?(ch) ? ch : '_' }.join
    flat.downcase
  end

  def outlook_token_name(name, legacy:)
    sanitized = legacy ? sanitize_legacy(name) : sanitize_current(name)
    safe = sanitized.sub(/\A[_-]+/, '').sub(/[_-]+\z/, '')
    safe = 'account' if safe.empty?
    "outlook_token_#{safe}_#{Digest::SHA256.hexdigest(name)[0, 16]}.json"
  end

  # TokenFileNames per backend, current name first (mailops.TokenFiles without
  # the ".prev" copies a login sets aside: live tests copy the token itself).
  def token_candidates(type, name)
    case type.to_s.downcase
    when 'gmail'
      ["token_#{sanitize_current(name)}.json", "token_#{sanitize_legacy(name)}.json"].uniq
    when 'outlook'
      [outlook_token_name(name, legacy: false), outlook_token_name(name, legacy: true),
       "outlook_token_#{sanitize_legacy(name)}.json"].uniq
    else
      []
    end
  end

  def user_home
    home = ENV.fetch('HOME', '')
    abort 'tui_probe: $HOME is not set; cannot find the user configuration' if home.empty?
    home
  end

  # cfg_g.ConfigDirIn: feral's, or mail_cli's while only that one exists.
  def user_config_dir
    feral = File.join(user_home, '.config', 'feral')
    legacy = File.join(user_home, '.config', 'mail_cli')
    return legacy if !File.directory?(feral) && File.directory?(legacy)

    feral
  end

  def read_json_object(path, what)
    data = JSON.parse(File.read(path))
    abort "tui_probe: #{what} #{path} is damaged (not a JSON object); refusing" unless data.is_a?(Hash)
    data
  rescue JSON::ParserError => e
    abort "tui_probe: #{what} #{path} is damaged (#{e.message}); refusing"
  end

  def find_live_entry(user_cfg, wanted)
    path = File.join(user_cfg, 'config.json')
    abort "tui_probe: no user config at #{path}; configure feral first" unless File.file?(path)
    entries = read_json_object(path, 'config.json').fetch('accounts', nil)
    abort "tui_probe: #{path} holds no accounts list; refusing --live" unless entries.is_a?(Array)
    matches = entries.select { |a| a.is_a?(Hash) && a['name'].is_a?(String) && a['name'].casecmp?(wanted) }
    abort "tui_probe: account #{wanted.inspect} is not configured in #{path}" if matches.empty?
    abort "tui_probe: account #{wanted.inspect} matches #{matches.length} accounts; refusing --live" if matches.length > 1
    matches.first
  end

  # accounts/<sanitized>/account.json folded over nothing: the loader lays it
  # over config.json's entry wholesale (keeping entry's name and lists), so a
  # missing file means the account is described by config.json alone.
  def read_account_json(user_cfg, name)
    path = File.join(user_cfg, 'accounts', sanitize_current(name), 'account.json')
    return nil unless File.file?(path)

    data = read_json_object(path, 'account.json')
    format = data['format']
    abort "tui_probe: #{path} is format #{format}, newer than this build reads; refusing --live" if format.is_a?(Numeric) && format > 1
    data
  end

  def read_account_list_file(user_cfg, name, key)
    sanitized = sanitize_current(name)
    candidates = [File.join(user_cfg, 'accounts', sanitized, "#{key}.json"),
                  File.join(user_cfg, "#{sanitized}_#{key}.json")]
    path = candidates.find { |p| File.file?(p) }
    return nil unless path

    data = JSON.parse(File.read(path))
    abort "tui_probe: list file #{path} is damaged (not a JSON array); refusing --live" unless data.is_a?(Array)
    data
  rescue JSON::ParserError => e
    abort "tui_probe: list file #{path} is damaged (#{e.message}); refusing --live"
  end

  def live_lists(user_cfg, entry)
    lists = {}
    %w[whitelist blacklist rules].each do |key|
      value = entry[key]
      value = read_account_list_file(user_cfg, entry.fetch('name'), key) unless value.is_a?(Array) && !value.empty?
      lists[key] = value if value.is_a?(Array) && !value.empty?
    end
    lists
  end

  # The account as the loader sees it, for the private config: account.json
  # wholesale when present (name kept from config.json, lists from entry or
  # their files), else config.json's entry. An mbox path's ~/ is expanded
  # against the real home, because the session's HOME would expand it wrongly.
  def merged_live_account(user_cfg, entry)
    account = (read_account_json(user_cfg, entry.fetch('name')) || entry).dup
    account['name'] = entry.fetch('name')
    %w[whitelist blacklist rules].each { |key| account.delete(key) }
    account.merge!(live_lists(user_cfg, entry))
    path = account['path']
    account['path'] = File.join(user_home, path[2..]) if path.is_a?(String) && path.start_with?('~/')
    account
  end

  # [destination name, bytes] of the account's token, or [nil, nil] for a
  # backend that has no token file. The current name is the destination, as
  # TokenPath computes it, even when the bytes were found under a legacy name.
  def live_token(user_cfg, account)
    candidates = token_candidates(account['type'], account.fetch('name'))
    return [nil, nil] if candidates.empty?

    found = candidates.find { |name| File.file?(File.join(user_cfg, name)) }
    if found.nil?
      abort "tui_probe: account #{account.fetch('name').inspect} has no token file in #{user_cfg} " \
            "(looked for #{candidates.join(', ')}); sign in first (feral account login)"
    end
    [candidates.first, File.binread(File.join(user_cfg, found))]
  end

  # Gmail reads its OAuth client credentials from credentials.json beside the
  # config (backend/gmail), so a copied token alone cannot sign in -- unlike
  # outlook, whose client is built in. config pull carries the file the same
  # way. [nil, nil] for every other backend; refused when gmail lacks it.
  def live_credentials(user_cfg, account)
    return [nil, nil] unless account['type'].to_s.downcase == 'gmail'

    path = File.join(user_cfg, 'credentials.json')
    unless File.file?(path)
      abort "tui_probe: gmail account #{account.fetch('name').inspect} needs #{path} beside its token; refusing --live"
    end

    ['credentials.json', File.binread(path)]
  end

  def prepare_live(wanted)
    abort 'tui_probe: --live needs an account name' if wanted.nil? || wanted.empty?
    user_cfg = user_config_dir
    account = merged_live_account(user_cfg, find_live_entry(user_cfg, wanted))
    unless account['account_type'].to_s.downcase == 'test'
      abort "tui_probe: refusing --live #{wanted.inspect}: account_type is " \
            "#{account['account_type'].inspect}, not \"test\"; a token is copied only for a test account"
    end
    token_name, token_data = live_token(user_cfg, account)
    cred_name, cred_data = live_credentials(user_cfg, account)
    { account: account, token_name: token_name, token_data: token_data,
      credentials_name: cred_name, credentials_data: cred_data }
  end
end
