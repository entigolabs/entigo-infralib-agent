package cli

import (
	"context"
	"errors"
	"github.com/entigolabs/entigo-infralib-agent/common"
	"github.com/urfave/cli/v3"
	"log"
	"os"
)

var flags = new(common.Flags)

func Run(ctx context.Context) {
	err := NewApp().Run(ctx, os.Args)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			os.Exit(1)
		}
		log.Fatal(&common.PrefixedError{Reason: err})
	}
}

func NewApp() *cli.Command {
	return &cli.Command{
		Name:     "ei-agent",
		Usage:    "entigo infralib agent",
		Commands: cliCommands(),
	}
}
