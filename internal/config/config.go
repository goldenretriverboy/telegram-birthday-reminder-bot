package config

import (
	"encoding/base64"
	"errors"
	"os"
	"strconv"

	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/secrets"
)

type Config struct {
	Token, Path, Model string
	Owner              int64
	Master             *secrets.Key
}

func DatabasePath() string {
	if p := os.Getenv("DB_PATH"); p != "" {
		return p
	}
	return "data/bot.db"
}

func Load() (Config, error) {
	c := Config{Token: os.Getenv("BOT_TOKEN"), Path: DatabasePath(), Model: os.Getenv("DEFAULT_MODEL")}
	id, e := strconv.ParseInt(os.Getenv("OWNER_USER_ID"), 10, 64)
	if e != nil || id <= 0 || c.Token == "" {
		return Config{}, errors.New("задайте BOT_TOKEN и положительный OWNER_USER_ID")
	}
	c.Owner = id

	if c.Model == "" {
		c.Model = "gpt-6.1-terra"
	}
	if raw := os.Getenv("MASTER_KEY"); raw != "" {
		b, e := base64.StdEncoding.DecodeString(raw)
		if e != nil || len(b) != 32 {
			return Config{}, errors.New("MASTER_KEY должен содержать 32 байта в base64")
		}
		c.Master = (*secrets.Key)(b)
	}
	return c, nil
}
