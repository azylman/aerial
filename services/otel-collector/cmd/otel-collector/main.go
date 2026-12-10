package main

import (
	"io"
	"log"
	"os"

	"github.com/spf13/cobra"
)

func run(cmd *cobra.Command, stderr io.Writer) int {
	if err := cmd.Execute(); err != nil {
		log.New(stderr, "", 0).Printf("collector server run finished with error: %v", err)
		return 1
	}
	return 0
}

func main() {
	os.Exit(run(newCommand(), os.Stderr))
}
