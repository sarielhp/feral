# frozen_string_literal: true

require 'digest'
require 'fileutils'
require 'json'

# Content-addressed per-step cache shared across tools/ entry points
# (lint, build, gate, check, commit, bump, install, release).
# Stored in .git/tooling-cache.json; invalidated automatically whenever
# the combined source/tools/environment digest changes.
module ToolingCache
  MUTEX = Mutex.new
  VULNCHECK_TTL = 3600

  module_function

  def enabled?
    ENV['TOOLING_NO_CACHE'] != '1'
  end

  def read(path, digest)
    return {} unless enabled? && File.file?(path)

    data = JSON.parse(File.read(path), symbolize_names: true)
    return {} unless data.is_a?(Hash) && data[:digest] == digest && data[:steps].is_a?(Hash)

    data[:steps]
  rescue JSON::ParserError, Errno::ENOENT
    {}
  end

  def fresh?(steps, name, ttl: nil)
    entry = steps[name.to_sym]
    return false unless entry.is_a?(Hash)
    return true if ttl.nil?

    entry[:at].is_a?(Numeric) && (Time.now.to_i - entry[:at]) <= ttl
  end

  def build_fresh?(steps, artifact_paths)
    entry = steps[:build]
    return false unless entry.is_a?(Hash) && entry[:artifacts].is_a?(Hash)

    recorded = entry[:artifacts]
    return false unless recorded.keys.map(&:to_s).sort == artifact_paths.keys.map(&:to_s).sort

    artifact_paths.all? do |rel, abs|
      File.file?(abs) && Digest::SHA256.file(abs).hexdigest == recorded[rel.to_sym]
    end
  end

  def record(path, digest, name, extra = {})
    return unless enabled?

    MUTEX.synchronize do
      steps = read(path, digest)
      steps[name.to_sym] = extra.merge(at: Time.now.to_i)
      write_atomic(path, JSON.generate(digest: digest, steps: steps))
    end
  rescue Errno::EACCES, Errno::EROFS
    nil
  end

  def write_atomic(path, content)
    FileUtils.mkdir_p(File.dirname(path))
    tmp = "#{path}.tmp-#{Process.pid}-#{Thread.current.object_id}"
    File.binwrite(tmp, content)
    File.rename(tmp, path)
  ensure
    FileUtils.rm_f(tmp) if tmp
  end
end
