class Pw < Formula
  desc "Cross-platform CLI tool to check and manage package updates across multiple package managers"
  homepage "https://github.com/karan-banwasi/Patchwork"
  version "0.4.0"
  license "MIT"

  on_macos do
    on_arm do
      url "https://github.com/karan-banwasi/Patchwork/releases/download/v0.4.0/pw-darwin-arm64", using: :nounzip
      sha256 "29406930c77fb8990c86558fb61590744f6307783efccdd612dba232d7675ce3"
    end

    on_intel do
      url "https://github.com/karan-banwasi/Patchwork/releases/download/v0.4.0/pw-darwin-amd64", using: :nounzip
      sha256 "2f7097c6a09e61f98d9d69dd50c03d5636b6ce71283dc39efd0cf6a1fa104152"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/karan-banwasi/Patchwork/releases/download/v0.4.0/pw-linux-arm64", using: :nounzip
      sha256 "6e9663424ceca9700d2a275b999b11792890fb19c1d529d62141120a5dd039c4"
    end

    on_intel do
      url "https://github.com/karan-banwasi/Patchwork/releases/download/v0.4.0/pw-linux-amd64", using: :nounzip
      sha256 "6003deba509a5c7d866dd7cb01f4eb8c92df54c9e1f82ea26a30f70509e4214a"
    end
  end

  head do
    url "https://github.com/karan-banwasi/Patchwork.git", branch: "main"
    depends_on "go" => :build
  end

  def install
    if build.head?
      system "go", "build", *std_go_args(ldflags: "-s -w -X github.com/karan-banwasi/patchwork/cmd.version=v#{version}"), "./cmd/pw"
    else
      binary = if OS.mac?
        Hardware::CPU.arm? ? "pw-darwin-arm64" : "pw-darwin-amd64"
      else
        Hardware::CPU.arm? ? "pw-linux-arm64" : "pw-linux-amd64"
      end
      bin.install binary => "pw"
    end
    generate_completions_from_executable(bin/"pw", "completion")
  end

  test do
    assert_match "Patchwork", shell_output("#{bin}/pw --help")
    assert_match version.to_s, shell_output("#{bin}/pw version")
  end
end
