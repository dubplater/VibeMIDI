//go:build !windows && !darwin

package main

import "fmt"

func main() {
	fmt.Println("VibeMIDI runs on Windows and macOS.")
}
