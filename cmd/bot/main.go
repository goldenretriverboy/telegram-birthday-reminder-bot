package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/go-telegram/bot"

	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/config"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/digest"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/research"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/scheduler"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/store"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/telegram"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/weather"
)

func main() {
	syscall.Umask(0077)
	offline := flag.Bool("check", false, "check storage and timezone offline")
	flag.Parse()
	if *offline {
		if err := check(config.DatabasePath()); err != nil {
			slog.Error("offline check failed", "error", err)
			os.Exit(1)
		}
		slog.Info("offline check passed: SQLite WAL, migrations, Asia/Almaty")
		return
	}
	if !run() {
		os.Exit(1)
	}
}

func run() bool {
	cfg, e := config.Load()
	if e != nil {
		slog.Error(e.Error())
		return false
	}
	db, e := store.Open(cfg.Path)
	if e != nil {
		slog.Error("cannot open SQLite")
		return false
	}
	defer db.Close()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	h := &telegram.Handler{DB: db, Owner: cfg.Owner, Model: cfg.Model}
	b, e := bot.New(cfg.Token, bot.WithSkipGetMe(), bot.WithNotAsyncHandlers(),
		bot.WithAllowedUpdates(bot.AllowedUpdates{"message", "callback_query", "my_chat_member"}),
		bot.WithDefaultHandler(h.Update), bot.WithErrorsHandler(func(error) { slog.Warn("Telegram polling error") }))
	if e != nil {
		slog.Error("Telegram initialization failed")
		return false
	}
	me, e := b.GetMe(ctx)
	if e != nil {
		slog.Error("Telegram getMe failed")
		return false
	}
	h.Username = me.Username
	h.Self = me.ID
	tg := telegram.Client{Bot: b}
	httpClient := &http.Client{Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ai := research.API{HTTP: httpClient, Read: research.ReadPage, Observe: func(u research.Usage) {
		slog.Info("OpenAI usage", "stage", u.Stage, "input_tokens", u.Input, "output_tokens", u.Output, "web_search_calls", u.Searches)
	}}
	h.API = tg
	h.Probe = ai
	h.Weather = weather.Client{HTTP: httpClient}
	h.Digest = &digest.Service{DB: db, Master: cfg.Master, Weather: h.Weather, AI: ai, Notify: func(ctx context.Context, actor int64, msg string) {
		if _, err := tg.Send(ctx, actor, msg); err != nil {
			slog.Warn("private notification failed")
		}
	}}
	if _, e = b.SetMyCommands(ctx, &bot.SetMyCommandsParams{Commands: telegram.Commands}); e != nil {
		slog.Warn("command menu unavailable")
	}
	s := scheduler.Scheduler{DB: db, Out: tg, Digest: h.Digest}
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	slog.Info("bot started", "ai_enabled", cfg.Master != nil)
	b.Start(ctx)
	cancel()
	<-done
	return true
}

// check uses an isolated temporary database alongside the configured file.
func check(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(dir, ".bot-check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	db, err := store.Open(filepath.Join(tmp, "check.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	var journal string
	if err = db.QueryRow("PRAGMA journal_mode").Scan(&journal); err != nil {
		return err
	}
	if journal != "wal" {
		return errors.New("WAL unavailable")
	}
	if _, err = db.Join(-1, "Offline"); err != nil {
		return err
	}
	loc, err := time.LoadLocation("Asia/Almaty")
	if err != nil {
		return err
	}
	_, offset := time.Date(2026, 1, 1, 0, 0, 0, 0, loc).Zone()
	if offset != 5*3600 {
		return errors.New("outdated timezone data")
	}
	return nil
}
