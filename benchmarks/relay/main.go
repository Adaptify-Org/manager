// The only server in the task container. Send Chat Completions over docker
// exec's stdio, not a TCP connection to the host. No provider credentials.
package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

func main() {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	in, out := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	var mu sync.Mutex
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"id": os.Args[1], "context_window": 1048576}}})
	})
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var request, reply json.RawMessage
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<20)).Decode(&request) != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if out.Encode(request) != nil || in.Decode(&reply) != nil {
			http.Error(w, "relay stopped", 502)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(reply)
	})
	fmt.Println(listener.Addr().(*net.TCPAddr).Port)
	server := http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	if err := server.Serve(listener); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
