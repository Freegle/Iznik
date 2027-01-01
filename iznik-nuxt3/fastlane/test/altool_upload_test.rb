# Run: ruby fastlane/test/altool_upload_test.rb (from iznik-nuxt3). Needs no gems: the part of fastlane that
# altool_upload.rb changes is stood in for below, as it is in fastlane 2.230.0.
require 'minitest/autorun'

module Fastlane
  VERSION = "2.230.0".freeze
end

module FastlaneCore
  module UI
    def self.success(_message); end
  end

  # What fastlane 2.230.0 does with altool's output: every ERROR line, and a bad exit, is a failure.
  class AltoolTransporterExecutor
    attr_reader :errors

    def execute(command, _hide_output)
      lines, exit_status = command
      @errors = lines.grep(/ERROR:\s+(.+)/i) { Regexp.last_match(1) }
      @errors << "The call to the altool completed with a non-zero exit status: #{exit_status}. This indicates a failure." unless exit_status.zero?
      yield(lines) if block_given?
      @errors.empty?
    end
  end
end

require_relative '../altool_upload'

class AltoolUploadTest < Minitest::Test
  STRAY = "2026-12-28 18:59:52.976 ERROR: [ContentDelivery.Uploader.84F0B6380] Failed to create URL for 'CDUploaderStateInfoResumeFilePath'. (4) The file doesn't exist.".freeze
  DONE = "UPLOAD SUCCEEDED with no errors".freeze
  REFUSED = "ERROR: [ContentDelivery.Uploader] The provided entity includes an attribute with a value that has already been used (-19232)".freeze

  def run_altool(lines, exit_status = 0, &block)
    @executor = FastlaneCore::AltoolTransporterExecutor.new
    @executor.execute([lines, exit_status], true, &block)
  end

  def test_an_upload_that_worked_is_a_success_whatever_altool_logged_as_it_tidied_up
    assert run_altool([STRAY, DONE])
    assert_empty @executor.errors
  end

  def test_an_upload_with_nothing_logged_is_still_a_success
    assert run_altool([DONE])
  end

  def test_an_upload_that_apple_refused_is_a_failure
    refute run_altool([REFUSED, "UPLOAD FAILED with 1 error"])
    refute_empty @executor.errors
  end

  def test_the_stray_line_alone_does_not_make_a_success
    refute run_altool([STRAY])
  end

  def test_a_bad_exit_is_a_failure_whatever_altool_said
    refute run_altool([STRAY, DONE], 1)
  end

  def test_the_caller_still_gets_every_line
    seen = nil
    run_altool([STRAY, DONE]) { |lines| seen = lines }
    assert_equal [STRAY, DONE], seen
  end
end
