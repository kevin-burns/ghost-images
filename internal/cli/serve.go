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
	noOpen := flags.Bool("no-open", false, "")
	if _, done, err := a.parse(flags, args); done || err != nil {
		return err
	}
	if *port < 0 || *port > 65535 {
		return mistake{errors.New("--port must be a number from 0 to 65535")}
	}
	var printed error
	err := a.Serve(ctx, *port, func(address string) {
		printed = a.print(fmt.Sprintf("ghost-images is at %s\nPress Ctrl-C to stop.\n", address))
		if *noOpen {
			return
		}
		if err := a.Browse(ctx, address); err != nil {
			_, _ = fmt.Fprintf(a.Stderr, "Could not open the browser: %s. Open the address above.\n", clean(err.Error()))
		}
	})
	return errors.Join(err, printed)
}
