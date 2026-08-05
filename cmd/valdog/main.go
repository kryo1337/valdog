package main

import (
	"fmt"
	"os"

	"github.com/kryo1337/valdog/internal/console"
	"github.com/kryo1337/valdog/internal/tray"
)

var (
	version       = "dev"
	defaultServer = "https://valdog.kryo.dev"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] == "tray" {
		exit(tray.Run(version, defaultServer))
		return
	}

	console.Attach()

	switch os.Args[1] {
	case "service":
		exit(serviceCmd())
	default:
		fmt.Fprintln(os.Stderr, "usage: valdog [service]")
		os.Exit(2)
	}
}

func exit(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
