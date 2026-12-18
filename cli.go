package kitepanel

import _ "embed"

//go:embed scripts/kitepanel-cli.sh
var cliScript []byte

// CLIScript is the "kitepanel" server command that kite-agent installs in /usr/local/bin.
func CLIScript() []byte { return cliScript }
