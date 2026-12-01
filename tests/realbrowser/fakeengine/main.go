// SPDX-License-Identifier: AGPL-3.0-or-later

// Command fakeengine is a stand-in OpenAI-API-compatible inference engine
// for the realbrowser test suite (tests/realbrowser) - not a real engine,
// just enough of vLLM/llama.cpp's own server contract
// (agent/connection.waitForReady, docs/AGENT.md's Engine readiness and
// health checks) to let a real sparky-agent load it, probe it ready, and
// keep reporting it healthy, so a test can exercise the real agent and
// central app without a real model, a GPU, or a network download. Built
// fresh by tests/realbrowser.buildFakeEngine via `go build` - never
// installed or shipped, and never used by the real product.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
)

func main() {
	port := flag.Int("port", 0, "port to listen on")
	alias := flag.String("alias", "fakeengine", "served model id, mirroring llama.cpp's --alias / vLLM's --served-model-name")
	// model and host are accepted and ignored - the real agent always
	// passes them (agent/connection.go's buildEngineLaunchArgs), and
	// flag.Parse rejects any flag it doesn't recognize.
	flag.String("model", "", "ignored - present only so the real agent's launch args parse")
	flag.String("host", "", "ignored - present only so the real agent's launch args parse")
	flag.Parse()
	if *port == 0 {
		log.Fatal("fakeengine: -port is required")
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data":   []map[string]any{{"id": *alias, "object": "model"}},
		})
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"role": "assistant", "content": "ok"}},
			},
		})
	})

	log.Printf("fakeengine: listening on :%d, serving model id %q", *port, *alias)
	log.Fatal(http.ListenAndServe(fmt.Sprintf(":%d", *port), mux))
}
