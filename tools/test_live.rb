#!/usr/bin/env ruby
# frozen_string_literal: true

require 'json'
require 'optparse'
require 'open3'

# Terminal ANSI color helpers
module Colors
  GREEN = "\e[32m"
  RED = "\e[31m"
  YELLOW = "\e[33m"
  CYAN = "\e[36m"
  BOLD = "\e[1m"
  RESET = "\e[0m"

  def self.success(str) = "#{GREEN}✔ #{str}#{RESET}"
  def self.fail(str)    = "#{RED}✖ #{str}#{RESET}"
  def self.warn(str)    = "#{YELLOW}⚠ #{str}#{RESET}"
  def self.info(str)    = "#{CYAN}ℹ #{str}#{RESET}"
end

# The Go harness loads account.json through cfg_g and verifies account_type
# before any live operation. Do not guess a test account from a name suffix
# or from config.json, whose account entries only contain name and type.
def suite_account(options)
  return if options[:readonly] && !options[:all] && !options[:mutate] && !options[:cli] && !options[:fuzz]

  account = options[:account] || ENV.fetch('FERAL_MUTATE_ACCOUNT', nil)
  abort 'Choose a configured test account with --account NAME or FERAL_MUTATE_ACCOUNT.' if account.to_s.strip.empty?

  account
end

def passed_leaf_tests(events)
  parents = events.filter_map { |event| event['Test']&.rpartition('/')&.first }.to_h { |name| [name, true] }
  events.count do |event|
    test = event['Test']
    test && event['Action'] == 'pass' && !parents.key?(test)
  end
end

def run_suite(name, env, test_pattern, verbose)
  puts "\n#{Colors::BOLD}=== Running #{name} ===#{Colors::RESET}"
  cmd = ['go', 'test', '-count=1', '-json', '-run', test_pattern, './integration/']
  # An inherited opt-in cannot widen a selected suite.
  flags = {
    'FERAL_LIVE' => nil, 'FERAL_LIVE_MUTATE' => nil, 'FERAL_MUTATE_ACCOUNT' => nil,
    'FERAL_LIVE_FUZZ' => nil, 'FERAL_LIVE_FUZZ_SEED' => nil
  }
  stdout, stderr, status = Open3.capture3(flags.merge(env), *cmd, chdir: File.expand_path('..', __dir__))
  events = stdout.each_line.map { |line| JSON.parse(line) }
  count = passed_leaf_tests(events)
  events.each { |event| print event['Output'] if event['Output'] } if verbose || !status.success?
  warn stderr unless stderr.empty?
  if !status.success? || count.zero?
    warn Colors.fail("#{name} failed (#{status}, #{count} tests passed)")
    return false
  end

  puts Colors.success("#{name} passed (#{count} tests)")
  true
rescue JSON::ParserError
  warn Colors.fail("#{name} emitted invalid test results")
  false
end

def parse_positive_int!(flag, value)
  abort "#{flag} must be a positive integer (got #{value.inspect})." unless value.match?(/\A[1-9]\d*\z/)
  value.to_i
end

def parse_non_negative_int!(flag, value)
  abort "#{flag} must be a non-negative integer (got #{value.inspect})." unless value.match?(/\A\d+\z/)
  value.to_i
end

def register_fuzz_options(opts, options)
  opts.on('-f', '--fuzz [STEPS]', 'Run the live fuzz suite (default 20 steps)') do |v|
    options[:fuzz] = true
    options[:fuzz_steps] = parse_positive_int!('--fuzz', v) if v
  end

  opts.on('--seed SEED', 'Seed for the live fuzz suite') do |v|
    options[:fuzz_seed] = parse_non_negative_int!('--seed', v)
  end
end

def parse_options
  options = {
    readonly: false,
    mutate: false,
    cli: false,
    all: false,
    fuzz: false,
    fuzz_steps: 20,
    fuzz_seed: nil,
    account: nil,
    verbose: true
  }

  OptionParser.new do |opts|
    opts.banner = 'Usage: tools/test_live.rb [options]'

    opts.on('-r', '--readonly', 'Run read-only live tests against all configured accounts') do
      options[:readonly] = true
    end

    opts.on('-m', '--mutate', 'Run mutating live tests against the designated test account') do
      options[:mutate] = true
    end

    opts.on('-c', '--cli', 'Run black-box CLI live tests against the designated test account') do
      options[:cli] = true
    end

    opts.on('-a', '--all', 'Run all live test suites (readonly, mutate, cli)') do
      options[:all] = true
    end

    register_fuzz_options(opts, options)

    opts.on('-A', '--account NAME', 'Required for mutation and CLI suites unless FERAL_MUTATE_ACCOUNT is set') do |v|
      options[:account] = v
    end

    opts.on('-q', '--quiet', 'Suppress verbose test output') do
      options[:verbose] = false
    end

    opts.on('-h', '--help', 'Show this help message') do
      puts opts
      exit 0
    end
  end.parse!

  # Default to running all suites if no specific suite selected
  options[:all] = true unless options[:readonly] || options[:mutate] || options[:cli] || options[:fuzz]

  options
end

def main
  options = parse_options
  account = suite_account(options)
  mutation = { 'FERAL_LIVE_MUTATE' => '1', 'FERAL_MUTATE_ACCOUNT' => account }
  fuzz_env = mutation.merge('FERAL_LIVE_FUZZ' => options[:fuzz_steps].to_s)
  fuzz_env['FERAL_LIVE_FUZZ_SEED'] = options[:fuzz_seed].to_s unless options[:fuzz_seed].nil?
  suites = {
    readonly: ['Read-Only Live Suite', { 'FERAL_LIVE' => '1' }, '^TestLive'],
    mutate: ["Mutating Live Suite (#{account})", mutation, '^TestMutation'],
    cli: ["CLI Black-Box Live Suite (#{account})", mutation, '^TestCLI'],
    fuzz: ["Live Fuzz Suite (#{account}, budget=#{options[:fuzz_steps]})", fuzz_env, '^TestMutationLiveFuzz']
  }
  selected = suites.select { |key, _| (options[:all] && key != :fuzz) || options[key] }
  passed = selected.values.count { |suite| run_suite(*suite, options[:verbose]) }
  puts "Live suites passed: #{passed} of #{selected.length}"
  exit 1 if passed.zero? || passed != selected.length
end

main if __FILE__ == $PROGRAM_NAME
