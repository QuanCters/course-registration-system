package main

import (
	"log/slog"
	"os"

	"course-registration-system/internal/server"
)

func main() {
	if err := server.Run(); err != nil {
		slog.Error("API stopped", "error", err)
		os.Exit(1)
	}
}
