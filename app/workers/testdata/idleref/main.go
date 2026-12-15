// Command idleref is the smallest HTTP server built with the standard library:
// one handler and no timers. It serves on the address given by -addr.
//
// It runs one garbage collection at start. The Go runtime forces a
// collection every 2 minutes only after a first one, so the server then
// wakes up for them like any server that has allocated some memory.
package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"runtime"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	flag.Parse()
	runtime.GC()
	http.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	if err := http.ListenAndServe(*addr, nil); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
