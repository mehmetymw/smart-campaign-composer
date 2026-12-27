// Package openfiles prepares a process for many connections at once.
package openfiles

import "os"

// Reserve makes room for n open files and connections. Linux enlarges the file table of a process
// each time it is full, at 64, 128, 256 and so on, and can hold up every new connection for 100 ms
// meanwhile. That is too long for requests that must leave on time. The table never shrinks, so
// filling it once at the start is enough.
func Reserve(n int) {
	files := make([]*os.File, 0, n)
	for range n {
		file, err := os.Open(os.DevNull)
		if err != nil {
			break // less room only means delays later
		}
		files = append(files, file)
	}
	for _, file := range files {
		_ = file.Close()
	}
}
