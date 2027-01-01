package web

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"time"
)

const (
	headerTimeout = 5 * time.Second
	readTimeout   = 15 * time.Second
	// writeTimeout allows for asking a model server about a model before a run.
	writeTimeout = time.Minute
	idleTimeout  = 2 * time.Minute
	// shutdownTimeout is how long the answers that are being written get to finish.
	shutdownTimeout = 3 * time.Second
)

// Run serves the app on 127.0.0.1, on the given port or a free one if it is 0, until ctx ends.
// It calls ready once with the address to open, which holds the token of this launch.
func Run(ctx context.Context, cfg Config, port int, ready func(address string)) (err error) {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	host := listener.Addr().String()
	_, used, err := net.SplitHostPort(host)
	if err != nil {
		return errors.Join(err, listener.Close())
	}
	token := rand.Text()
	s, err := New(ctx, cfg, host, used, token)
	if err != nil {
		return errors.Join(err, listener.Close())
	}
	defer func() { err = errors.Join(err, s.Close()) }()
	// A wrong setting or a broken index is better said here than on a page.
	if _, err := s.open(ctx, false); err != nil && !errors.Is(err, ErrNoIndex) {
		return errors.Join(err, listener.Close())
	}

	server := &http.Server{
		Handler:           s,
		ReadHeaderTimeout: headerTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	ready("http://" + host + "/?token=" + token)
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	limit, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if server.Shutdown(limit) != nil {
		return server.Close() // a browser that keeps a connection busy does not keep the program
	}
	return nil
}
