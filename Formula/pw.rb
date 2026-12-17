class Pw < Formula
  desc "Cross-platform CLI tool to check and manage package updates across multiple package managers"
  homepage "https://github.com/karan-banwasi/Patchwork"
  version "0.5.0"
  license "MIT"

  on_macos do
    on_arm do
      url "https://github.com/karan-banwasi/Patchwork/releases/download/v0.5.0/pw-darwin-arm64", using: :nounzip
      sha256 "86225b76ae44608c786ea5841a4c7a24da9fa54cd751e54ee69b3e3e88f0fe53"
    end

    on_intel do
      url "https://github.com/karan-banwasi/Patchwork/releases/download/v0.5.0/pw-darwin-amd64", using: :nounzip
      sha256 "01bc1ce358faa907b85b30f009be0eb00d523bf1f281f8cfd70cd9fce9ea03b9"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/karan-banwasi/Patchwork/releases/download/v0.5.0/pw-linux-arm64", using: :nounzip
      sha256 "729d14a606375a3af7ba7f9094870617599701a3635b56222067fb90cf00508b"
    end

    on_intel do
      url "https://github.com/karan-banwasi/Patchwork/releases/download/v0.5.0/pw-linux-amd64", using: :nounzip
      sha256 "fb4c393b56a769f362e689d0b4ec2367514131a7d11790943642bffc60f6c5d4"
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
      chmod 0755, bin/"pw"
    end
    generate_completions_from_executable(bin/"pw", "completion")
  end

  test do
    assert_match "Patchwork", shell_output("#{bin}/pw --help")
    assert_match version.to_s, shell_output("#{bin}/pw version")
  end
end
