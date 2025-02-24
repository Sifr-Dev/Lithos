// Lithos prototype entry point (the document database).
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println("Lithos 0.1.0-proto")
		return
	}
	fmt.Println("Lithos: prototype ready")
}
