# Apple's uploader, altool, logs an ERROR line as it tidies up after an upload that worked, from Xcode 27.2.
# fastlane before 2.240.0 takes any such line for a failure (https://github.com/fastlane/fastlane/issues/30586).
# This is the fix from 2.240.0: when altool ends normally and says the upload succeeded, it did.
#
# Delete this file, and the line in the Fastfile that loads it, once fastlane is 2.240.0 or later.
module AltoolUpload
  SUCCEEDED = "UPLOAD SUCCEEDED with no errors".freeze
  ENDED_BADLY = "non-zero exit status".freeze

  def execute(command, hide_output)
    lines = []
    ok = super do |all_lines|
      lines = all_lines || []
      yield(all_lines) if block_given?
    end
    return ok if ok
    return ok if @errors.any? { |error| error.include?(ENDED_BADLY) }
    return ok if lines.none? { |line| line.include?(SUCCEEDED) }

    FastlaneCore::UI.success("altool says the upload succeeded, so the errors above are not a failure")
    @errors.clear
    true
  end
end

if Gem::Version.new(Fastlane::VERSION) < Gem::Version.new("2.240.0")
  FastlaneCore::AltoolTransporterExecutor.prepend(AltoolUpload)
end
