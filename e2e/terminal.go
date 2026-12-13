//go:build ignore

package main

import (
	"fmt"
	"strings"
)

func main() {
	redBar := "\x1b[48;2;255;0;0m" + strings.Repeat(" ", 40) + "\x1b[0m"
	greenBar := "\x1b[48;2;0;255;0m" + strings.Repeat(" ", 40) + "\x1b[0m"

	for range 8 {
		fmt.Println(redBar)
	}
	for range 8 {
		fmt.Println(greenBar)
	}
}
