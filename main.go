package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/oskarrrrrrr/massive-coop/core"
	"github.com/oskarrrrrrr/massive-coop/store"
	"github.com/oskarrrrrrr/massive-coop/tictactoe"
	"github.com/oskarrrrrrr/massive-coop/web"
)

func main() {
	address := flag.String("address", ":8080", "where to listen")
	database := flag.String("db", "games.db", "file with the history")
	turn := flag.Duration("turn", 15*time.Second, "time for voting")
	reveal := flag.Duration("reveal", 5*time.Second, "time for showing the result, the die rolls for most of it")
	maxPerIP := flag.Int("max-per-ip", 50, "connections from one address, 0 for no limit")
	static := flag.String("static", "", "directory to take the page from, instead of the program itself")
	flag.Parse()
	if *turn <= 0 || *reveal <= 0 {
		fmt.Fprintln(os.Stderr, "The times have to be longer than 0.")
		os.Exit(2)
	}

	config := web.Config{
		Rules: tictactoe.Rules{}, // the only place to change for another game
		Crowd: core.Config{
			Turn:   *turn,
			Hurry:  2 * time.Second,
			Reveal: *reveal,
			Over:   8 * time.Second,
			Tally:  500 * time.Millisecond,
		},
		Solo: core.Config{
			Turn:   0,
			Hurry:  700 * time.Millisecond,
			Reveal: *reveal * 3 / 4,
			Over:   6 * time.Second,
			Tally:  time.Second,
		},
		MaxPerIP: *maxPerIP,
	}
	if *static != "" {
		config.Static = os.DirFS(*static)
	}
	if err := run(*address, *database, config); err != nil {
		slog.Error("Stopped.", "error", err)
		os.Exit(1)
	}
}

func run(address, database string, config web.Config) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	history, err := store.Open(database)
	if err != nil {
		return err
	}
	defer history.Close()

	server := web.NewServer(config, history)
	var game sync.WaitGroup
	game.Go(func() { server.Run(ctx) })
	defer game.Wait() // before closing the history
	defer stop()

	listener := http.Server{
		Addr:              address,
		Handler:           server,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      30 * time.Second, // not for websockets
		IdleTimeout:       2 * time.Minute,
	}
	go func() {
		<-ctx.Done()
		timeout, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		listener.Shutdown(timeout)
	}()
	slog.Info("Started.", "address", address)
	if err := listener.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
