// Lithos prototype entry point (the document database).
// prototype entry point for Lithos
package main

import (
	"fmt"
	"os"
	"strings"
)

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		fmt.Println("Lithos: prototype ready")
		return
	}
	switch args[0] {
	case "--version":
		fmt.Println("Lithos 0.1.0-proto")
	case "words":
		fmt.Println(countWords(strings.Join(args[1:], " ")))
	default:
		fmt.Println("hello, " + args[0])
	}
}
