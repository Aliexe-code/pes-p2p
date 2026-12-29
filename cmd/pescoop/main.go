package main

import (
	"fmt"
	"os"

	"pescoop/internal/app"
)

func main() {
	if err := app.Run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "pescoop:", err)
		os.Exit(1)
	}
}
