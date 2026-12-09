module github.com/kaset-player/kaset-server

go 1.26.0

require (
	github.com/google/uuid v1.6.0
	github.com/spf13/cobra v1.10.1
	golang.org/x/crypto v0.59.0
	golang.org/x/text v0.44.0
)

require (
	github.com/charmbracelet/x/ansi v0.10.1 // indirect
	golang.org/x/sys v0.50.0 // indirect
)

require (
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/kaset-player/kaset-protocol v0.0.0-20261206200502-0d2ed35afdef
	github.com/lucasb-eyer/go-colorful v1.2.0 // indirect
	github.com/mattn/go-runewidth v0.0.16 // indirect
	github.com/rivo/uniseg v0.4.7 // indirect
	github.com/spf13/pflag v1.0.9 // indirect
)

replace github.com/kaset-player/kaset-protocol => ../kaset-protocol
