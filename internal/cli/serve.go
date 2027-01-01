package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
)

func (a App) serve(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	port := flags.Int("port", 0, "")
	if _, done, err := a.parse(flags, args); done || err != nil {
		return err
	}
	if *port < 0 || *port > 65535 {
		return mistake{errors.New("--port must be a number from 0 to 65535")}
	}
	var printed error
	err := a.Serve(ctx, *port, func(address string) {
		printed = a.print(fmt.Sprintf("Open this address in your browser:\n  %s\nPress Ctrl-C to stop.\n", address))
	})
	return errors.Join(err, printed)
}
