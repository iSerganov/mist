package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/iSerganov/mist"
	"github.com/iSerganov/mist/internal/station"
	"github.com/spf13/cobra"
	"golang.org/x/sync/errgroup"
)

// adminTokenEnv holds the admin API's bearer token. It is not a flag, so it
// never shows in a process listing.
const adminTokenEnv = "MIST_ADMIN_TOKEN"

type serveOptions struct {
	dir, key, message, addr string
}

func newServeCmd() *cobra.Command {
	o := &serveOptions{}
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run a live station that hides a message in what it plays",
		Long: "  Play --dir in a loop as one Ogg Vorbis stream over HTTP, the current\n" +
			"  message sealed for --key into every 8 s frame. PUT /admin/message with\n" +
			"  \"Authorization: Bearer $" + adminTokenEnv + "\" changes it from the next frame.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runServe(cmd.Context(), o) },
	}
	f := cmd.Flags()
	f.StringVar(&o.dir, "dir", "", "folder of tracks to play, in name order")
	f.StringVarP(&o.key, "key", "k", "", "recipient public key file")
	f.StringVarP(&o.message, "data", "d", "", "message to carry until an admin changes it")
	f.StringVar(&o.addr, "addr", ":8000", "address to listen on")
	for _, name := range []string{"dir", "key", "data"} {
		_ = cmd.MarkFlagRequired(name)
	}
	return cmd
}

func runServe(ctx context.Context, o *serveOptions) error {
	token := os.Getenv(adminTokenEnv)
	if token == "" {
		return fmt.Errorf("set %s to the admin API's token", adminTokenEnv)
	}
	pub, err := readKey(o.key, mist.PublicKeySize)
	if err != nil {
		return err
	}
	em, err := mist.NewEmitter(pub)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	st := station.New(em, station.NewFolder(o.dir, mist.Probe, log), mist.Text(o.message))
	ln, err := net.Listen("tcp", o.addr)
	if err != nil {
		return err
	}
	header("serve")
	field("listen", bold("http://"+ln.Addr().String()+station.Mount), "")
	field("admin", bold("PUT /admin/message"), "")
	step("on air…")

	srv := &http.Server{Handler: st.Handler(token), ReadHeaderTimeout: 10 * time.Second}
	g, ctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		err := st.Run(ctx)
		// Run has closed the stream, so each listener's handler is
		// sending its last pages and returning; give them time to.
		stopCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if srv.Shutdown(stopCtx) != nil {
			_ = srv.Close()
		}
		return err
	})
	g.Go(func() error {
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	})
	if err := g.Wait(); err != nil {
		return err
	}
	success("off air")
	return nil
}
