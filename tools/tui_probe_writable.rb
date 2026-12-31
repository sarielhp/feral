# frozen_string_literal: true

# tui_probe_writable.rb -- the --writable variant of `tools/tui_probe --live`.
#
# A writable session runs `tui` without --read-only, so delete, spam, move,
# undo, snooze and the screener act for real. It exists only for a test
# account (TuiProbeLive.prepare_live has already refused anything else) and
# keeps the damage to a folder of its own:
#
#   * before the TUI starts, a run-named folder (FeralProbe-<id>) is filled
#     with copies of the synthetic screen and interactive fixtures, each with
#     a Message-ID of its own (<probe-<id>-N@feral-probe.example>), through
#     `feral label upload` in the session's private HOME;
#   * the account's folder listing (`label list`, counts included) is saved
#     first, and `report` lists every line that changed since -- the
#     check that nothing outside the run folder, Trash and Spam moved;
#   * the copied account is forced writable (`read_only: false`), because an
#     account that refuses would only simulate.
#
# Nothing here deletes messages: the run folder is left for a person to
# remove (`feral -A ACCOUNT label rm %FeralProbe-<id>`), and `spam del` is
# never reachable from the TUI.

require 'open3'

module TuiProbeWritable
  FIXTURE_GLOBS = %w[testdata/screens/*.eml testdata/interactive/*.eml].freeze
  COPIES = 2
  CLI_TIMEOUT = 300

  module_function

  def folder_name(id)
    "FeralProbe-#{id.split('-').last.gsub(/[^A-Za-z0-9]/, '')}"
  end

  # with_message_id replaces (or adds) the Message-ID header of raw.
  def with_message_id(raw, msgid)
    head, sep, body = raw.partition(/\r?\n\r?\n/)
    dropping = false
    lines = head.split(/\r?\n/).reject do |l|
      # a folded continuation belongs to the field before it
      dropping = l.match?(/\AMessage-ID:/i) || (dropping && l.match?(/\A[ \t]/))
    end
    "Message-ID: #{msgid}\n#{lines.join("\n")}#{sep}#{body}"
  end

  def fixture_messages(root, id)
    files = FIXTURE_GLOBS.flat_map { |g| Dir.glob(File.join(root, g)) }.sort
    raise '--writable found no fixtures to upload' if files.empty?
    (1..COPIES).flat_map do |copy|
      files.each_with_index.map do |f, i|
        with_message_id(File.binread(f), "<probe-#{id}-#{copy}-#{i}@feral-probe.example>")
      end
    end
  end

  def cli(env, bin, account, *args)
    timeout = ENV.fetch('PATH', '').split(':').map { |d| File.join(d, 'timeout') }.find { |t| File.executable?(t) }
    raise '--writable needs timeout(1) on PATH' if timeout.nil?

    cmd = [timeout, CLI_TIMEOUT.to_s, bin, '--account', account, *args]
    out, status = Open3.capture2e(env, *cmd, in: File::NULL)
    [out, status.success?]
  end

  # listing is the account's folder tree with counts, as label list prints it.
  def listing(env, bin, account)
    out, ok = cli(env, bin, account, 'label', 'list')
    raise "--writable could not list #{account}'s folders:\n#{out}" unless ok
    out.lines.map(&:rstrip).reject { |l| l.empty? || l.match?(/\A[=─]+\z/) || l.start_with?('Saving credential', '[*]') }
  end

  # prepare uploads the run folder and saves the baseline listing; it returns
  # the folder's name for the session state.
  def prepare(work, env, bin, account, mbox_text)
    folder = folder_name(File.basename(work))
    File.write(File.join(work, 'writable-before.txt'), listing(env, bin, account).join("\n"))
    mbox = File.join(work, 'probe.mbox')
    File.binwrite(mbox, mbox_text)
    out, ok = cli(env, bin, account, 'label', 'create', folder)
    raise "--writable could not create #{folder}:\n#{out}" unless ok

    out, ok = cli(env, bin, account, 'label', 'upload', "%#{folder}", mbox)
    raise "--writable could not fill #{folder}:\n#{out}" unless ok
    folder
  end

  # report prints what changed in the folder listing since the session began.
  def report(dir, env, bin, account, folder)
    before = File.read(File.join(dir, 'writable-before.txt')).lines.map(&:chomp)
    after = listing(env, bin, account)
    gone = before - after
    added = after - before
    puts "writable session on #{account}; run folder #{folder} (remove it with: feral -A #{account} label rm %#{folder})"
    puts(gone.empty? && added.empty? ? 'folder listing unchanged' : 'folder listing changed:')
    gone.each { |l| puts "  - #{l}" }
    added.each { |l| puts "  + #{l}" }
  end
end
