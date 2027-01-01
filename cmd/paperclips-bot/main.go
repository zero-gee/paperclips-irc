package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"paperclips-irc/internal/bot"
	"paperclips-irc/internal/config"
	"paperclips-irc/internal/irc"
	"paperclips-irc/internal/store"
)

func main() {
	cfgPath := flag.String("config", "config.json", "path to JSON config file")
	logLevel := flag.String("log-level", "info", "log level: debug, info, warn, error")
	flag.Parse()

	var lvl slog.Level
	switch *logLevel {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: lvl}))

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		logger.Error("invalid configuration", "err", err)
		os.Exit(1)
	}
	logger.Info("configuration loaded", "summary", cfg.RedactedString())

	st := store.NewShardedStore(cfg.MaxPlayers)
	if loaded, usedBak, err := st.Load(cfg.DataDir); err != nil {
		logger.Error("failed to load state", "err", err)
		os.Exit(1)
	} else {
		logger.Info("state loaded", "players", loaded, "used_backup", usedBak, "data_dir", cfg.DataDir)
	}
	now := time.Now().Unix()
	st.RefreshLeaderboard(now, now-600)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var router *bot.Router
	client := irc.NewClient(cfg, logger, func(ev irc.IncomingEvent) {
		router.Enqueue(ev)
	})
	router = bot.NewRouter(cfg, st, client, logger)
	router.Start(ctx)

	var bgWG sync.WaitGroup

	// Background simulation tick loop for recently active players.
	bgWG.Add(1)
	go func() {
		defer bgWG.Done()
		ticker := time.NewTicker(time.Duration(cfg.TickIntervalSec) * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case t := <-ticker.C:
				nowU := t.Unix()
				ms := st.TickActiveWindow(nowU, nowU-600)
				for _, m := range ms {
					router.AnnounceMilestone(m)
				}
			}
		}
	}()

	// Background leaderboard refresh loop.
	bgWG.Add(1)
	go func() {
		defer bgWG.Done()
		ticker := time.NewTicker(time.Duration(cfg.LeaderboardRefreshSec) * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case t := <-ticker.C:
				nowU := t.Unix()
				st.RefreshLeaderboard(nowU, nowU-600)
			}
		}
	}()

	// Background periodic atomic snapshot save loop.
	bgWG.Add(1)
	go func() {
		defer bgWG.Done()
		ticker := time.NewTicker(time.Duration(cfg.SaveIntervalSec) * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if st.IsDirty() {
					if err := st.Save(cfg.DataDir); err != nil {
						logger.Error("periodic save failed", "err", err)
					} else {
						logger.Debug("periodic snapshot saved", "players", st.PlayerCount())
					}
				}
			}
		}
	}()

	// Run IRC client until shutdown signal (sends QUIT directly before closing socket on ctx.Done()).
	if err := client.Run(ctx); err != nil && err != context.Canceled {
		logger.Error("IRC client exited with error", "err", err)
	}

	logger.Info("shutting down gracefully...")
	bgWG.Wait()
	router.Wait()

	if err := st.Save(cfg.DataDir); err != nil {
		logger.Error("final snapshot save failed", "err", err)
		os.Exit(1)
	}
	logger.Info("shutdown complete", "players_saved", st.PlayerCount())
}
