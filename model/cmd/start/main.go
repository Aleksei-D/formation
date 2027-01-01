package main

import (
	"fmt"
	"os"

	"github.com/Aleksei-D/formation/model"
)

func main() {
	if err := model.Run(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
