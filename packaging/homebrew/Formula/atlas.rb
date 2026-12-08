# typed: false
# frozen_string_literal: true

# Template for Formula/atlas.rb in the tap repository (forgen-team/homebrew-tap). Fill in VERSION and
# the sha256 values from checksums.txt for each release (docs/RELEASE.md). Unlike the cask that
# goreleaser generates (macOS only), this also installs on Linux (Homebrew on Linux).
class Atlas < Formula
  desc "Evidence-backed map of a codebase's business rules, systems and owners"
  homepage "https://github.com/forgen-team/atlas"
  version "VERSION" # e.g. 0.5.0 (without the leading v)
  license "MIT"

  on_macos do
    url "https://github.com/forgen-team/atlas/releases/download/v#{version}/atlas-v#{version}-macos-universal.tar.gz"
    sha256 "SHA256_MACOS_UNIVERSAL"
  end

  on_linux do
    on_intel do
      url "https://github.com/forgen-team/atlas/releases/download/v#{version}/atlas-v#{version}-linux-amd64.tar.gz"
      sha256 "SHA256_LINUX_AMD64"
    end
    on_arm do
      url "https://github.com/forgen-team/atlas/releases/download/v#{version}/atlas-v#{version}-linux-arm64.tar.gz"
      sha256 "SHA256_LINUX_ARM64"
    end
  end

  def install
    bin.install "atlas"
  end

  def caveats
    <<~EOS
      Start:  atlas init ~/work     (builds the map from the git repositories under the folder and opens the UI)
      UI:     atlas                 (http://127.0.0.1:4720)
    EOS
  end

  test do
    assert_match "atlas v#{version}", shell_output("#{bin}/atlas -version")
  end
end
