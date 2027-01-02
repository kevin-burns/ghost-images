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
	write := flags.Bool("write", false, "")
	if _, done, err := a.parse(flags, args); done || err != nil {
		return err
	}
	if *port < 0 || *port > 65535 {
		return mistake{errors.New("--port must be a number from 0 to 65535")}
	}
	allowed := ""
	if *write {
		allowed = "\nThe app may write alt texts to your site. It asks before each run.\n"
	}
	var printed error
	err := a.Serve(ctx, *port, *write, func(address string) {
		printed = a.print(fmt.Sprintf("The web app is running. To use it, open this address in your web browser:\n\n  %s\n\n"+
			"In most terminals you can hold Cmd (on a Mac) or Ctrl and click the address. Or copy it\n"+
			"and paste it into the address bar of your browser.\n\n"+
			"Keep this window open while you use the app. To stop it, press Ctrl-C here.\n%s", address, allowed))
	})
	return errors.Join(err, printed)
}
