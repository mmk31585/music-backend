package config

import "os"

type LogConfig struct {
	Level string
	Dir   string
}

func loadLogConfig() LogConfig {
	level := os.Getenv("LOG_LEVEL")
	if level == "" {
		level = "debug"
	}
	dir := os.Getenv("LOG_DIR")
	if dir == "" {
		dir = "log"
	}
	return LogConfig{
		Level: level,
		Dir:   dir,
	}
}
