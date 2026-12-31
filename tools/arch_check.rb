#!/usr/bin/env ruby
# frozen_string_literal: true

# Architecture guard: the layering the modularity rewrite established, checked
# as cheaply as it can be. Each rule records what it prevents, because a bare
# failure message is not enough to act on a year from now.
#
# Run on its own, or as a fast check of tools/gate.

require 'open3'

root = File.expand_path('..', __dir__)
Dir.chdir(root)

failures = []

# grep exits 1 for no matches. An unavailable package, repository or
# executable means the check did not run and must fail the gate.
def query(*args, grep: false)
  output, diagnostic, status = Open3.capture3(*args)
  return output if status.success? || (grep && status.exitstatus == 1)

  abort "Architecture check failed running #{args.first} (#{status}): #{diagnostic.strip}"
end

def imports(*packages)
  query('go', 'list', '-f', '{{.ImportPath}} {{join .Imports " "}}', *packages)
end

# The module path, so the rules below name packages the way `go list` prints
# them, whatever the module is called.
MODULE = query('go', 'list', '-m').strip
abort 'Architecture check could not identify the Go module' if MODULE.empty?

fail_rule = lambda do |rule, why, offenders|
  failures << [rule, why, offenders]
end

# Packages below the user interface: they report, they do not print.
BELOW_UI = %w[backend mailclient cache email calendar contacts label report spam scan
              organize show last sieve train message_info terminal browser outbox watcher pgp
              transfer snooze followup].freeze

# 1. No presentation below the UI layer.
offenders = []
BELOW_UI.each do |dir|
  next unless Dir.exist?(dir)

  out = query('grep', '-rn', 'fmt\.Print\|Color[A-Za-z]*\.Print', '--include=*.go', dir, grep: true)
  out.lines.each do |line|
    next if line =~ /_test\.go:/
    # Prose about the rule is not a violation of it.
    next if line =~ %r{:\s*(//|\*)}

    offenders << line.strip
  end
end
unless offenders.empty?
  fail_rule.call('no printing below the UI',
                 'These layers must report through report.Reporter, or write to an io.Writer ' \
                 'the caller supplies. Printing here cannot be redirected, cannot be asserted ' \
                 'on without swapping os.Stdout, and corrupts the TUI display.',
                 offenders)
end

# 2. No UI imports below the UI layer.
out = imports('./backend/...', './mailclient/...', './cache/...')
offenders = out.lines.grep(%r{#{Regexp.escape(MODULE)}/(ui|tui)(\s|$)}).map(&:strip)
unless offenders.empty?
  fail_rule.call('no UI imports below the UI',
                 'A backend that imports a rendering package cannot be used by any other front end.',
                 offenders)
end

# 3. Only mailops may name a concrete backend.
out = imports('./...')
offenders = out.lines.select do |l|
  path = l.split.first.to_s
  l.include?("#{MODULE}/backend/") &&
    !path.start_with?("#{MODULE}/backend") &&
    path != "#{MODULE}/mailops"
end
offenders.map! { |l| l.split.first }
unless offenders.empty?
  fail_rule.call('only mailops names a backend',
                 'Choosing a backend is the factory\'s job. Importing gmail, outlook, jmap or ' \
                 'mbox anywhere else reintroduces the coupling AccountOps and mailops exist to remove.',
                 offenders)
end

# 4. No CLI flag state below the CLI.
out = query('grep', '-rn', '--exclude-dir=.git', '--exclude-dir=.claude', 'app\.Flag', '--include=*.go', '.', grep: true)
offenders = out.lines.reject do |l|
  l =~ %r{^\./cli/} || l =~ %r{^\./app/} || l =~ /_test\.go:/ ||
    l =~ %r{:\s*(//|\*)} || l =~ %r{^\./tools/}
end.map(&:strip)
unless offenders.empty?
  fail_rule.call('no CLI flags below the CLI',
                 'Reading the parser\'s globals makes a package impossible to call with ' \
                 'different options from the TUI, or twice in one test. Pass an options struct.',
                 offenders)
end

# 5. transfer sits beside mailops, below every user interface and orchestrator.
out = imports('./transfer/...')
offenders = out.lines.select do |l|
  l.split.drop(1).any? { |imp| imp =~ %r{^#{Regexp.escape(MODULE)}/(cli|tui|runner|ui|mailops)(/|$)} }
end.map(&:strip)
unless offenders.empty?
  fail_rule.call('transfer imports nothing above it',
                 'transfer is the move protocol splice and the TUI share. If it reaches up into ' \
                 'a user interface or the factory, one of them can no longer use it, and how a ' \
                 'source removes a message belongs to the caller\'s Remover, not to a backend import.',
                 offenders)
end

# 6. A system folder is found by its role, not by comparing names.
NAME = '/?(\[gmail\]/)?(trash|spam|junk|junk email|sent|sent items|sent mail|drafts?|archive|deleted items)'
MATCHES = "(EqualFold|HasSuffix|HasPrefix|Contains|FromServer)\\([^\"]*\"#{NAME}\"".freeze
# Each exception says why a name is enough there.
NAMED_ON_PURPOSE = {
  'organize/organize.go' => 'IsAuthoredFolder answers for the usual names without asking the server',
  'tui/tui_compose_draft.go' => 'the name of the drafts folder an upload is about to create'
}.freeze
out = query('git', 'grep', '--untracked', '-niE', MATCHES, '--', '*.go', ':!*_test.go', ':!backend',
            ':!label/role.go', ':!integration', grep: true)
offenders = out.lines.map(&:strip).reject { |l| NAMED_ON_PURPOSE.key?(l.split(':').first) }
unless offenders.empty?
  fail_rule.call('no system folder found by its name',
                 'Ask the client for SystemFolder(role), or mailclient.IsSpamFolder. A mailbox may hold ' \
                 'a Trash beside its own Deleted Items, or have its folders in another language.',
                 offenders)
end

if failures.empty?
  puts "\e[32m✔ Architecture check passed\e[0m"
  exit 0
end

failures.each do |rule, why, offenders|
  puts "\e[31m✗ #{rule}\e[0m"
  puts "  #{why}"
  offenders.first(20).each { |o| puts "    #{o}" }
  puts "    ... and #{offenders.size - 20} more" if offenders.size > 20
  puts
end
exit 1
