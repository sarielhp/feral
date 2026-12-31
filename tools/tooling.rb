# frozen_string_literal: true

require 'digest'
require 'etc'
require 'fileutils'
require 'json'
require 'open3'
require_relative 'cache'
require_relative 'settings'

# Copied beside the entry points; no runtime dependency on the standards checkout.
module Tooling
  ANSI = /\e\[[\d;]*m/
  VERSION = /\A(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)\z/
  DEEP_TOOLS = %w[govulncheck gocritic shadow revive dupl].freeze
  HELP_FLAGS = %w[-h --help].freeze
  PRINT_MU = Mutex.new

  module_function

  def setup
    Dir.chdir(File.realpath(File.expand_path('..', __dir__)))
    abort 'go.mod missing; adapt these tools in a Go repository' unless File.file?('go.mod')
    ENV['PATH'] = search_paths.join(File::PATH_SEPARATOR)
    # go.mod decides the Go version: auto runs the newer of the local Go and
    # the toolchain line, downloading it when needed. A GOTOOLCHAIN=local in
    # the environment or in go env would quietly build with whatever is
    # installed, and govulncheck then reports that Go's standard library.
    ENV['GOTOOLCHAIN'] = 'auto'
  end

  # A settings constant, or default when a project's settings.rb predates it.
  def setting(name, default)
    ToolSettings.const_defined?(name) ? ToolSettings.const_get(name) : default
  end

  # The Go version go runs with here: under auto, the newer of the local
  # installation and the go.mod toolchain line.
  def go_version
    run(executable('go'), 'env', 'GOVERSION').strip
  end

  # Moves the go.mod toolchain line to the latest patch of the Go in use, so a
  # release builds with a standard library govulncheck accepts. A toolchain
  # line below the local Go is ignored by auto, so the gate scanned whatever
  # the machine had installed, and its advisories blocked every release until
  # someone upgraded by hand.
  def update_toolchain
    return unless setting(:UPDATE_TOOLCHAIN, true)

    running = go_version
    return unless running.match?(/\Ago\d+\.\d+\.\d+\z/)

    before = File.read('go.mod')
    run(executable('go'), 'get', "toolchain@#{running}")
    run(executable('go'), 'get', 'toolchain@patch')
    return if File.read('go.mod') == before

    puts "toolchain moved to #{go_version}; the full gate expects analyzers built with it (go-install-tools)"
  end

  # The Go that built an analyzer, from its embedded build information, or nil
  # when it has none.
  def analyzer_go_version(path)
    out, _err, status = capture(executable('go'), 'version', '-m', path)
    return nil unless status.success?

    out.lines.first.to_s[/:\s+(go\d+\.\d+\.\d+)\s*\z/, 1]
  end

  # An analyzer built for another Go misreads this one's export data: gocritic
  # once flagged every type assertion after a patch release. The full gate
  # names the mismatch instead of reporting its symptoms.
  def check_analyzer_toolchains
    running = go_version
    return unless running.match?(/\Ago\d+\.\d+\.\d+\z/)

    stale = (%w[staticcheck] + DEEP_TOOLS).filter_map do |name|
      built = analyzer_go_version(executable(name))
      "#{name} (#{built})" if built && built != running
    end
    raise "analyzers built with another Go than #{running}: #{stale.join(', ')}; run go-install-tools" unless stale.empty?
  end

  def search_paths
    configured = [ENV.fetch('GOBIN', nil), ENV['GOPATH']&.split(File::PATH_SEPARATOR)&.map { |path| File.join(path, 'bin') }]
    (configured.flatten.compact + ENV.fetch('PATH', '').split(File::PATH_SEPARATOR) +
      [File.expand_path('~/.go/bin'), File.expand_path('~/go/bin')]).uniq
  end

  def executable(name)
    if ToolSettings::TOOLS.key?(name)
      path = ToolSettings::TOOLS.fetch(name)
      raise "required tool missing: #{name} at #{path}" unless File.file?(path) && File.executable?(path)

      return File.expand_path(path)
    end
    path = search_paths.map { |dir| File.join(dir, name) }.find { |file| File.file?(file) && File.executable?(file) }
    raise "required tool missing: #{name}; bootstrap separately with authorization" unless path

    File.expand_path(path)
  end

  def capture(*args, env: {})
    Open3.capture3(env, [args.first, args.first], *args.drop(1))
  rescue SystemCallError => e
    raise "cannot execute #{args.first}: #{e.message}"
  end

  def run(*args, env: {})
    out, err, status = capture(*args, env: env)
    PRINT_MU.synchronize do
      $stdout.write(out)
      $stderr.write(err)
    end
    raise "command failed (#{status.exitstatus || status.termsig}): #{args.inspect}" unless status.success?

    out
  end

  def analyzer_env
    { 'GOMAXPROCS' => [Etc.nprocessors / 4, 2].max.to_s }
  end

  def run_parallel(tasks)
    errors = tasks.map do |task|
      Thread.new do
        task.call
        nil
      rescue StandardError => e
        e
      end
    end.map(&:value)
    failure = errors.compact.first
    raise failure if failure
  end

  def git(*args)
    out, err, status = capture('git', *args)
    raise "git #{args.first} failed: #{out}#{err}" unless status.success?

    out
  end

  def script(name, *)
    path = File.join(Dir.pwd, 'tools', name)
    raise "required entry point missing or not executable: tools/#{name}" unless File.file?(path) && File.executable?(path)

    run(path, *)
  end

  def contained_path(path)
    root = Dir.pwd
    target = File.expand_path(path)
    raise "artifact must be inside repository: #{path}" unless target.start_with?("#{root}/")

    ancestor = target
    ancestor = File.dirname(ancestor) until File.exist?(ancestor) || File.symlink?(ancestor)
    resolved = File.realpath(ancestor)
    raise "artifact symlink escapes repository: #{path}" unless resolved == root || resolved.start_with?("#{root}/")

    forbidden = target.include?('/.git/') || target == File.join(root, '.git') || target.start_with?("#{root}/tools/")
    forbidden ||= %w[.go .mod .sum].include?(File.extname(target))
    raise "artifact cannot target source/control files: #{path}" if forbidden
    raise "artifact target cannot be a symlink: #{path}" if File.symlink?(target)

    target
  end

  def artifacts
    return ToolSettings::ARTIFACTS unless ToolSettings::ARTIFACTS.nil?
    return {} if Dir.glob('*.go').all? { |path| path.end_with?('_test.go') }

    name = run(executable('go'), 'list', '-f', '{{.Name}}', '.').strip
    return {} unless name == 'main'

    { File.join('bin', File.basename(Dir.pwd)) => '.' }
  end

  def cache_context(digest = nil)
    resolved = digest || input_digest
    [resolved, ToolingCache.read(state_path('cache'), resolved)]
  end

  def cached_step(steps, digest, name, ttl: nil)
    return false if ToolingCache.fresh?(steps, name, ttl: ttl)

    yield
    ToolingCache.record(state_path('cache'), digest, name)
    true
  end

  def artifact_paths
    artifacts.each_key.to_h { |rel| [rel, contained_path(rel)] }
  end

  def build(env: {}, digest: nil, steps: nil)
    digest, steps = cache_context(digest) if digest.nil? || steps.nil?
    paths = artifact_paths
    if ToolingCache.build_fresh?(steps, paths)
      puts 'Build passed (cached)'
      return false
    end

    outputs = artifacts.transform_keys { |path| contained_path(path) }
    run(executable('go'), 'build', *ToolSettings::BUILD_PACKAGES, env: env)
    outputs.each do |path, package|
      FileUtils.mkdir_p(File.dirname(path))
      run(executable('go'), 'build', '-o', path, package, env: env)
    end
    hashes = paths.transform_values { |abs| Digest::SHA256.file(abs).hexdigest }
    ToolingCache.record(state_path('cache'), digest, :build, artifacts: hashes)
    puts 'Build passed'
    true
  end

  def findings(lines)
    lines.map(&:strip).reject(&:empty?).tally
  end

  def baseline_check(name, current)
    baseline = "tools/#{name}-baseline.txt"
    allowed = File.file?(baseline) ? findings(File.readlines(baseline, chomp: true)) : {}
    fresh = current.flat_map { |line, count| [line] * [count - allowed.fetch(line, 0), 0].max }
    raise "#{name}: new findings:\n#{fresh.join("\n")}" unless fresh.empty?

    puts "#{name}: #{current.values.sum} findings accepted by explicit baseline" unless current.empty?
  end

  def staticcheck(env: {})
    out, err, status = capture(executable('staticcheck'), '-f', 'json', './...', env: env)
    raise "staticcheck execution failed: #{out}#{err}" unless [0, 1].include?(status.exitstatus) && err.empty?

    records = out.lines.map { |line| JSON.parse(line) }
    raise 'staticcheck failed without findings' if !status.success? && records.empty?
    raise "staticcheck package loading/compile failure:\n#{out}" if records.any? { |issue| issue.fetch('code') == 'compile' }

    issues = records.map { |issue| JSON.generate(issue) }
    baseline_check('staticcheck', findings(issues))
  end

  def audit
    out, err, status = capture(executable('go-audit'), '--strict', '--quiet', '.')
    clean = out.gsub(ANSI, '')
    issues = clean.lines.select { |line| line.include?('[FAIL]') }.map(&:strip)
    expected = err.gsub(ANSI, '').strip.match?(/\AError: \d+ file\(s\) and \d+ function\(s\) exceed their hard limit in strict mode\.\z/)
    valid = status.success? && err.empty?
    valid ||= status.exitstatus == 1 && expected && !issues.empty?
    raise "go-audit execution failed: #{out}#{err}" unless valid

    baseline_check('go-audit', findings(issues))
  end

  def lint(env: {}, digest: nil, steps: nil)
    %w[go staticcheck go-audit].each { |name| executable(name) }
    digest, steps = cache_context(digest) if digest.nil? || steps.nil?
    specs = {
      vet: -> { run(executable('go'), 'vet', './...', env: env) },
      staticcheck: -> { staticcheck(env: env) },
      audit: -> { audit }
    }
    pending = specs.reject { |name, _| ToolingCache.fresh?(steps, name) }
    if pending.empty?
      puts 'Lint passed (cached)'
      return false
    end

    run_parallel(pending.map { |name, fn| -> { cached_step(steps, digest, name, &fn) } })
    puts 'Lint passed'
    true
  end

  def deep_review(env: analyzer_env, digest: nil, steps: nil)
    digest, steps = cache_context(digest) if digest.nil? || steps.nil?
    specs = [
      [:govulncheck, ToolingCache::VULNCHECK_TTL, -> { run(executable('govulncheck'), './...', env: env) }],
      [:gocritic, nil, -> { check_gocritic(env: env) }],
      [:shadow, nil, -> { run(executable('go'), 'vet', "-vettool=#{executable('shadow')}", './...', env: env) }],
      [:revive, nil, -> { run(executable('revive'), '-set_exit_status', '-exclude', 'vendor/...', './...', env: env) }],
      [:dupl, nil, -> { check_dupl }]
    ]
    pending = specs.reject { |name, ttl, _| ToolingCache.fresh?(steps, name, ttl: ttl) }
    return false if pending.empty?

    check_analyzer_toolchains
    run_parallel(pending.map { |name, ttl, fn| -> { cached_step(steps, digest, name, ttl: ttl, &fn) } })
    true
  end

  def check_gocritic(env: {})
    out = run(executable('gocritic'), 'check', './...', env: env)
    raise "gocritic findings:\n#{out}" unless out.strip.empty?
  end

  def check_dupl
    out = run(executable('dupl'), '-threshold', '50', *dupl_files)
    return if out.strip.empty? || out.strip == 'Found total 0 clone groups.'

    raise 'dupl reported clone groups; review and adapt the explicit project check'
  end

  # The Go files dupl compares: what git tracks or would add, never a walk of
  # '.'. A walk reached the public repository's working clone in
  # .git/publish and nested worktrees under .claude/worktrees, and reported
  # every file as a clone of its own copy there.
  def dupl_files
    git('ls-files', '--cached', '--others', '--exclude-standard', '--', '*.go')
      .lines(chomp: true).select { |path| File.file?(path) }
  end

  def check_format
    out = run(executable('gofmt'), '-s', '-l', '.')
    raise "formatting required:\n#{out}" unless out.strip.empty?
  end

  def ordered_test_packages
    out, _err, status = capture(executable('go'), 'list', './...')
    return ['./...'] unless status.success?

    pkgs = out.lines(chomp: true).reject(&:empty?)
    slow, rest = pkgs.partition { |p| p.end_with?('/tui', '/cli', '/interactive') || p == pkgs.first }
    slow + rest
  end

  def offline_test_env
    ENV.keys.grep(/\A(?:FERAL|MAIL_CLI)_(?:LIVE|MUTATE|INTERACTIVE|MONKEY)/).to_h { |name| [name, nil] }
  end

  def static_gate_tasks(env, digest, steps)
    tasks = []
    tasks << -> { cached_step(steps, digest, :format) { check_format } } unless ToolingCache.fresh?(steps, :format)
    unless ToolingCache.fresh?(steps, :tidy)
      tasks << -> { cached_step(steps, digest, :tidy) { run(executable('go'), 'mod', 'tidy', '-diff', env: env) } }
    end
    tasks << -> { lint(env: env, digest: digest, steps: steps) }
    unless ToolSettings::FAST_CHECKS.empty? || ToolingCache.fresh?(steps, :fast_checks)
      tasks << -> { cached_step(steps, digest, :fast_checks) { ToolSettings::FAST_CHECKS.each { |args| run(*args) } } }
    end
    tasks
  end

  def run_gate_with_cache(tasks)
    ran = false
    mu = Mutex.new
    run_parallel(tasks.map { |fn| -> { ran_task = fn.call; mu.synchronize { ran ||= ran_task } } })
    ran
  end

  def static_gate
    %w[go gofmt staticcheck go-audit].each { |name| executable(name) }
    tree = tree_digest
    digest = Digest::SHA256.hexdigest("#{tree}\0#{run_environment}")
    steps = ToolingCache.read(state_path('cache'), digest)
    ran = run_gate_with_cache(static_gate_tasks(analyzer_env, digest, steps))
    raise 'gate changed source or verification inputs; inspect changes and rerun' if ran && tree != tree_digest

    puts ran ? 'Static pre-check passed (full gate runs in bump)' : 'Static pre-check passed (cached)'
  end

  def test_task(full, digest, steps)
    key = full ? :test_race : :test_fast
    hit = ToolingCache.fresh?(steps, key) || (!full && ToolingCache.fresh?(steps, :test_race))
    return nil if hit

    test_args = ['go', 'test', *(full ? ['-race'] : []), '-timeout', ToolSettings::TEST_TIMEOUT, *ordered_test_packages]
    -> { cached_step(steps, digest, key) { run(executable(test_args.first), *test_args.drop(1), env: offline_test_env) } }
  end

  def gate_tasks(full, digest, steps)
    env = analyzer_env
    tasks = static_gate_tasks(env, digest, steps)
    test_fn = test_task(full, digest, steps)
    tasks << test_fn if test_fn
    tasks << -> { build(env: env, digest: digest, steps: steps) }
    if full
      tasks << -> { deep_review(env: env, digest: digest, steps: steps) }
      unless ToolSettings::FULL_CHECKS.empty? || ToolingCache.fresh?(steps, :full_checks)
        tasks << -> { cached_step(steps, digest, :full_checks) { ToolSettings::FULL_CHECKS.each { |args| run(*args) } } }
      end
    end
    tasks
  end

  def gate(full)
    %w[go gofmt staticcheck go-audit].each { |name| executable(name) }
    DEEP_TOOLS.each { |name| executable(name) } if full
    tree = tree_digest
    digest = Digest::SHA256.hexdigest("#{tree}\0#{run_environment}")
    steps = ToolingCache.read(state_path('cache'), digest)
    # Tests and tools keep their scratch files under /tmp/<user>/feral, never in /tmp itself.
    scratch = File.join('/tmp', ENV.fetch('USER', 'user'), 'feral')
    FileUtils.mkdir_p(scratch)
    ENV['TMPDIR'] = scratch
    ran = run_gate_with_cache(gate_tasks(full, digest, steps))
    raise 'gate changed source or verification inputs; inspect changes and rerun' if ran && tree != tree_digest

    label = full ? 'Full' : 'Fast'
    puts ran ? "#{label} gate passed" : "#{label} gate passed (cached)"
  end

  def state_path(name)
    git('rev-parse', '--git-path', "tooling-#{name}.json").strip
  end

  def head
    git('rev-parse', 'HEAD').strip
  end

  def tree_digest(exclude_version: false)
    files = git('ls-files', '-c', '-o', '--exclude-standard', '-z').split("\0")
    files.select! { |path| File.exist?(path) || File.symlink?(path) }
    files.concat(Dir.glob('tools/**/*', File::FNM_DOTMATCH).select { |path| File.file?(path) })
    files.push('go.mod', 'go.sum', ToolSettings::VERSION_FILE)
    files.concat(ToolSettings::VERIFICATION_INPUTS.flat_map { |pattern| Dir.glob(pattern, File::FNM_DOTMATCH) })
    files -= [ToolSettings::VERSION_FILE] if exclude_version
    digest = Digest::SHA256.new
    files.uniq.sort.each { |path| digest << file_input(path) }
    digest.hexdigest
  end

  def input_digest(exclude_version: false, include_env: true)
    tree = tree_digest(exclude_version: exclude_version)
    return tree unless include_env

    Digest::SHA256.hexdigest("#{tree}\0#{run_environment}")
  end

  def file_input(path)
    return "#{path}\0missing\0" unless File.exist?(path)

    resolved = File.symlink?(path) ? File.realpath(path) : path
    "#{path}\0#{resolved}\0#{File.binread(path)}\0#{File.stat(path).mode & 0o777}\0"
  end

  def run_environment
    goenv, err, status = capture(executable('go'), 'env', '-json')
    raise "go env failed: #{err}" unless status.success?

    tools = (%w[go gofmt staticcheck go-audit] + DEEP_TOOLS).map do |name|
      path = ToolSettings::TOOLS[name] ||
             search_paths.map { |dir| File.join(dir, name) }.find { |file| File.file?(file) && File.executable?(file) }
      [name, path, path && File.file?(path) ? Digest::SHA256.file(path).hexdigest : nil]
    end
    configuration = JSON.parse(goenv)
    configuration.delete('GOGCCFLAGS') # Go includes a different temporary build directory on each query.
    JSON.generate([configuration, tools, ENV.to_h.select { |key, _| key.start_with?('GO', 'CGO', 'CC', 'CXX') }])
  end

  def record(level)
    data = { head: head, level: level, inputs: input_digest }
    data[:metadata_inputs] = input_digest(exclude_version: true) if metadata_version?
    File.write(state_path('verification'), JSON.generate(data))
  end

  def verified?(metadata: false)
    path = state_path('verification')
    return false unless File.file?(path)

    data = JSON.parse(File.read(path), symbolize_names: true)
    return false unless data.is_a?(Hash)

    key = metadata ? :metadata_inputs : :inputs
    data[:head] == head && data[:level] == 'full' && data[key] == input_digest(exclude_version: metadata)
  rescue JSON::ParserError
    false
  end

  def metadata_version?
    return false unless ToolSettings::VERSION_KIND == :metadata
    return false unless ToolSettings::VERSION_UPDATE.empty?

    format = '{{.Dir}}|{{join .EmbedFiles ","}},{{join .TestEmbedFiles ","}},{{join .XTestEmbedFiles ","}}'
    out = run(executable('go'), 'list', '-f', format, './...')
    version = File.expand_path(ToolSettings::VERSION_FILE)
    out.lines.none? do |line|
      dir, paths = line.strip.split('|', 2)
      paths.to_s.split(',').any? { |path| File.expand_path(path, dir) == version }
    end
  end

  def commit(message, full)
    gate(full)
    stage_and_commit(message, full ? 'full' : 'fast')
  end

  def commit_for_release(message)
    static_gate
    stage_and_commit(message, 'static')
  end

  def stage_and_commit(message, level)
    checked = input_digest
    git('add', '-A')
    git('commit', '-m', message)
    raise 'commit hook changed checked inputs; run the gate again before releasing' unless checked == input_digest

    record(level)
    puts "Committed: #{message}"
  end

  def upstream
    branch = git('symbolic-ref', '--short', 'HEAD').strip
    remote = git('config', '--get', "branch.#{branch}.remote").strip
    ref = git('config', '--get', "branch.#{branch}.merge").strip
    raise 'release requires a remote branch upstream' if remote.empty? || remote == '.' || !ref.start_with?('refs/heads/')

    git('check-ref-format', ref)
    destinations = git('remote', 'get-url', '--push', '--all', remote).lines.map(&:strip)
    raise 'release requires exactly one upstream push destination' unless destinations.length == 1

    [destinations.first, ref]
  end

  def version
    path = contained_path(ToolSettings::VERSION_FILE)
    raise "versioned releases unsupported: missing #{path}" unless File.file?(path)

    value = File.read(path).strip
    raise "invalid semantic version: #{value.inspect}" unless VERSION.match?(value)

    [path, value]
  end

  def bump
    if File.exist?(state_path('release'))
      raise 'unfinished release; use tools/bump --resume after inspecting local state, or --abandon if nothing was published'
    end

    remote, ref = upstream
    path, current = version
    raise 'bump requires a clean working tree; commit or snapshot first' unless git('status', '--porcelain').empty?

    update_toolchain
    reuse = metadata_version? && verified?(metadata: true)
    updated = current.split('.').tap { |parts| parts[-1] = (parts[-1].to_i + 1).to_s }.join('.')
    File.write(state_path('release'), JSON.generate(base: head, version: updated, remote: remote, ref: ref))
    File.write(path, "#{updated}\n")
    ToolSettings::VERSION_UPDATE.each { |args| run(*args) }
    script(reuse ? 'build' : 'gate', *('--full' unless reuse))
    checked = input_digest
    git('add', '-A')
    git('commit', '-m', "chore: bump version to #{updated}")
    raise 'commit hook changed checked release inputs; inspect and recheck before publishing' unless checked == input_digest

    data = { base: nil, commit: head, version: updated, remote: remote, ref: ref }
    File.write(state_path('release'), JSON.generate(data))
    push_release(data)
  rescue StandardError => e
    raise "#{e.message}\nLocal state retained. Inspect changes; tools/bump --resume never increments the version; " \
          'tools/bump --abandon drops an unpublished release.'
  end

  def resume
    path = state_path('release')
    raise 'no interrupted release to resume' unless File.file?(path)

    data = JSON.parse(File.read(path), symbolize_names: true)
    data = complete_pending_commit(data) unless data[:commit]
    raise 'HEAD or working tree changed since release commit' unless head == data.fetch(:commit) && git('status', '--porcelain').empty?

    push_release(data)
  end

  # Drops a pending release that never reached the remote, so a bump that can
  # no longer resume (HEAD moved, the fix needed a commit) does not need its
  # state file deleted by hand. The bump commit goes only while HEAD is still
  # that commit; an uncommitted pending version is restored. Other files the
  # bump touched are listed, not reverted.
  def abandon
    path = state_path('release')
    raise 'no interrupted release to abandon' unless File.file?(path)

    data = JSON.parse(File.read(path), symbolize_names: true)
    data[:commit] ? drop_release_commit(data) : restore_pending_version(data)
    FileUtils.rm_f(path)
    puts "Abandoned release #{data.fetch(:version)}; nothing was published"
    left = git('status', '--porcelain')
    puts "Left for inspection:\n#{left}" unless left.empty?
  end

  def drop_release_commit(data)
    commit = data.fetch(:commit)
    if git('ls-remote', data.fetch(:remote), data.fetch(:ref)).split.first == commit
      raise 'the release already reached the remote; finish it with tools/bump --resume'
    end
    raise 'HEAD is no longer the release commit; inspect and remove it by hand' unless head == commit
    raise 'abandon requires a clean working tree' unless git('status', '--porcelain').empty?

    git('reset', '--keep', "#{commit}^")
  end

  def restore_pending_version(data)
    file, value = version
    git('checkout', 'HEAD', '--', file) if value == data.fetch(:version)
  end

  def complete_pending_commit(data)
    raise 'HEAD changed before pending release commit; inspect, then drop it with tools/bump --abandon' unless head == data.fetch(:base)
    raise 'pending version changed; inspect local files' unless version.last == data.fetch(:version)

    script('gate', '--full')
    checked = input_digest
    git('add', '-A')
    git('commit', '-m', "chore: bump version to #{data.fetch(:version)}")
    raise 'commit hook changed checked inputs; inspect local state' unless checked == input_digest

    data[:commit] = head
    File.write(state_path('release'), JSON.generate(data))
    data
  end

  def push_release(data)
    sha, remote, ref = data.values_at(:commit, :remote, :ref)
    git('push', remote, "#{sha}:#{ref}")
    actual = git('ls-remote', '--exit-code', remote, ref).split.first
    raise "remote verification mismatch: expected #{sha}, got #{actual.inspect}" unless actual == sha

    FileUtils.rm_f(state_path('verification'))
    FileUtils.rm_f(state_path('release'))
    puts "Released #{data.fetch(:version)}: #{sha} pushed and verified"
  end

  def install
    targets = ToolSettings::INSTALL_TARGETS
    raise 'installation unsupported: declare INSTALL_TARGETS in tools/settings.rb' if targets.empty?

    sources = artifacts
    targets.each_key { |source| raise "installation source is not a declared artifact: #{source}" unless sources.key?(source) }
    build
    targets.each { |source, destination| install_target(contained_path(source), destination) }
    install_links
    puts 'Installation verified'
  end

  def install_target(built, destination)
    raise "installation target must be absolute: #{destination}" unless destination.start_with?('/')
    raise "installation target cannot be a directory: #{destination}" if File.directory?(destination)

    installer = bin_installer_for(destination)
    arch_link = installer && File.symlink?(destination) && File.readlink(destination) == '_arch_exec'
    raise "installation target cannot be a symlink: #{destination}" if File.symlink?(destination) && !arch_link

    return install_via_bin_installer(installer, built, destination) if installer

    replace_file(built, destination)
    raise "installed artifact mismatch: #{destination}" unless Digest::SHA256.file(built) == Digest::SHA256.file(destination)
    raise "installed permissions mismatch: #{destination}" unless File.stat(built).mode == File.stat(destination).mode
  end

  def install_via_bin_installer(installer, built, destination)
    ok = system(installer, '--dir', File.dirname(destination), '--name', File.basename(destination), built)
    raise "install_bin failed: #{destination}" unless ok

    actual = arch_installed_path(destination)
    raise "installed artifact mismatch: #{destination}" unless Digest::SHA256.file(built) == Digest::SHA256.file(actual)
    raise "installed binary not executable: #{actual}" unless File.executable?(actual)
  end

  def bin_installer_for(destination)
    installer = File.expand_path('~/bin/install_bin')
    dispatcher = File.join(File.dirname(destination), '_arch_exec')
    return installer if File.executable?(installer) && File.exist?(dispatcher)

    nil
  end

  def arch_installed_path(destination)
    return destination unless File.symlink?(destination) && File.readlink(destination) == '_arch_exec'

    uname = Etc.uname
    platform = "#{uname[:sysname].downcase}-#{uname[:machine]}"
    File.join(File.dirname(destination), 'arch', platform, File.basename(destination))
  end

  # Each declared link replaces whatever is at its path -- an old binary, or a
  # link -- by rename, as replace_file does, and is read back. A directory there
  # is refused.
  def install_links
    links = defined?(ToolSettings::INSTALL_LINKS) ? ToolSettings::INSTALL_LINKS : {}
    links.each do |link, target|
      raise "installation link must be absolute: #{link}" unless link.start_with?('/')
      raise "installation link target must be a name beside it: #{target}" if target.include?('/')
      raise "installation link cannot replace a directory: #{link}" if File.directory?(link) && !File.symlink?(link)

      staged = "#{link}.installing-#{Process.pid}"
      FileUtils.rm_f(staged)
      File.symlink(target, staged)
      File.rename(staged, link)
      raise "installed link mismatch: #{link}" unless File.readlink(link) == target
    ensure
      FileUtils.rm_f(staged) if staged
    end
  end

  # Copy beside the destination, then rename over it. Writing into the
  # destination itself fails with ETXTBSY while the installed binary is running
  # (an open TUI or `watch`); a rename swaps the directory entry instead, so the
  # running process keeps the old file and the next launch gets the new one. It
  # also means an interrupted install never leaves a half-written binary.
  def replace_file(source, destination)
    FileUtils.mkdir_p(File.dirname(destination))
    staged = "#{destination}.installing-#{Process.pid}"
    FileUtils.cp(source, staged, preserve: true)
    File.rename(staged, destination)
  ensure
    FileUtils.rm_f(staged) if staged
  end

  def release(message, install_requested)
    published = false
    upstream
    version
    commit_for_release(message)
    script('bump')
    published = true
    return unless install_requested

    script('install')
  rescue StandardError => e
    state = if published
              'Release published and verified; installation failed. Retry tools/install separately.'
            else
              'Release did not complete; the message above says which step failed and what, if anything, was published.'
            end
    raise "#{e.message}\n#{state}"
  end

  # A script's help is printed, and nothing else happens, whenever -h or
  # --help is among its arguments. Scripts took any lone argument as their
  # commit message, so `tools/release --help` committed pending work as
  # "--help", bumped the version and published the tag.
  def entry(help = nil)
    if ARGV.intersect?(HELP_FLAGS)
      puts help || "#{File.basename($PROGRAM_NAME)}: no help written for this script"
      exit
    end
    setup
    yield
  rescue StandardError => e
    abort e.message
  end

  # A commit message is what the commit is called for good once it is pushed,
  # so one that looks like an option -- a mistyped --ful, a --dry-run this
  # script does not have -- is refused rather than committed.
  def commit_message(text)
    raise 'the commit message is empty' if text.strip.empty?
    raise "refusing a commit message that looks like an option: #{text}" if text.start_with?('-')

    text
  end
end
