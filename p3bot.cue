schema: 1
platforms: ["linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"]
binaries: kb: {package: "./cmd/kb", skill: true}
data: [
	"~/.config/kb",
	"~/.local/share/kb",
	"~/.local/state/kb",
	"~/Library/Application Support/kb",
	"~/.agents/p3bot/kb",
]
dependencies: git: {
	description: "git 2.31 or later, which runs every document store"
	any_of: ["git"]
	obtain: {
		linux:  "Install git with your package manager"
		darwin: "Run xcode-select --install, or brew install git"
	}
}
