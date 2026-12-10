// The archive fixtures only need these two executable entry points.
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func main() {
	switch strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") {
	case "llama-server":
		os.Exit(fakeServer(os.Args[1:]))
	case "ffmpeg":
		os.Exit(fakeFFmpeg(os.Args[1:]))
	default:
		fmt.Fprintln(os.Stderr, "unexpected fake ASR executable name")
		os.Exit(2)
	}
}

func fakeLog(format string, args ...any) {
	if p := os.Getenv("ASR_FAKE_LOG"); p != "" {
		f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err == nil {
			fmt.Fprintf(f, format+"\n", args...)
			f.Close()
		}
	}
}

func fakeServer(args []string) int {
	mode := os.Getenv("ASR_FAKE_SERVER")
	if mode == "glibc" {
		fmt.Fprintln(os.Stderr, "./llama-server: /lib64/libc.so.6: version `GLIBC_2.28' not found (required by ./libggml-base.so)")
		return 1
	}
	if code, err := strconv.ParseUint(os.Getenv("ASR_FAKE_EXIT"), 0, 32); err == nil {
		os.Exit(int(code))
	}
	if len(args) == 1 && args[0] == "--version" {
		fakeLog("version")
		fmt.Fprintln(os.Stderr, "version: 1 (fake)")
		return 0
	}
	fakeLog("serve %s", strings.Join(args, " "))
	flags := map[string]string{}
	for i := 0; i+1 < len(args); i++ {
		if strings.HasPrefix(args[i], "-") {
			flags[args[i]] = args[i+1]
		}
	}
	if mode == "illegal-serve" {
		fmt.Fprintln(os.Stderr, "load_backend: loaded CPU backend\nIllegal instruction (core dumped)")
		return 132
	}
	if b, _ := os.ReadFile(flags["--mmproj"]); !bytes.HasPrefix(b, []byte("GGUF")) {
		fmt.Fprintln(os.Stderr, "clip_init: failed to load model: invalid magic\nsrv load_model: failed to load multimodal model, '"+flags["--mmproj"]+"'")
		return 1
	}
	if b, _ := os.ReadFile(flags["-m"]); !bytes.HasPrefix(b, []byte("GGUF")) {
		fmt.Fprintln(os.Stderr, "gguf_init_from_file_impl: invalid magic characters: 'BAD!'\nllama_model_load: error loading model: llama_model_loader: failed to load model")
		return 1
	}
	key, _ := os.ReadFile(flags["--api-key-file"])
	l, err := net.Listen("tcp", "127.0.0.1:"+flags["--port"])
	if err != nil {
		fmt.Fprintln(os.Stderr, "couldn't bind HTTP server socket:", err)
		return 1
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"status":"ok"}`)) })
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		fakeCompletion(w, r, key, mode)
	})
	http.Serve(l, mux)
	return 0
}

func fakeCompletion(w http.ResponseWriter, r *http.Request, key []byte, mode string) {
	if r.Header.Get("Authorization") != "Bearer "+string(key) {
		http.Error(w, "invalid api key", http.StatusUnauthorized)
		return
	}
	if mode == "crash-once" {
		marker := filepath.Join(os.Getenv("ASR_FAKE_DIR"), "crashed")
		if _, err := os.Stat(marker); err != nil {
			os.WriteFile(marker, nil, 0o600)
			os.Exit(3)
		}
	}
	var req struct {
		Messages []struct {
			Content []struct {
				Type       string                        `json:"type"`
				Text       string                        `json:"text"`
				InputAudio struct{ Data, Format string } `json:"input_audio"`
			} `json:"content"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) != 1 || len(req.Messages[0].Content) != 2 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	wav, _ := base64.StdEncoding.DecodeString(req.Messages[0].Content[0].InputAudio.Data)
	text := ""
	if len(wav) > 44 {
		text = string(bytes.TrimRight(wav[44:], "\x00"))
	}
	json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
		"message": map[string]string{"content": "language English<asr_text>" + text}}}})
}

func fakeFFmpeg(args []string) int {
	joined := strings.Join(args, " ")
	switch {
	case joined == "-version":
		fakeLog("ffmpeg-version")
		fmt.Println("ffmpeg version fake")
		return 0
	case strings.HasSuffix(joined, "-filters"):
		fmt.Println(" ... atempo  A->A  Adjust audio tempo.\n ... aresample A->A Resample audio data.")
		return 0
	}
	fakeLog("ffmpeg %s", joined)
	input := ""
	for i, a := range args {
		if a == "-i" && i+1 < len(args) {
			input = args[i+1]
		}
	}
	data, err := os.ReadFile(input)
	if err != nil {
		fmt.Fprintln(os.Stderr, input+": No such file or directory")
		return 1
	}
	if bytes.HasPrefix(data, []byte("NOAUDIO")) {
		fmt.Fprintln(os.Stderr, "Stream map '0:a:0' matches no streams.")
		return 1
	}
	pattern := args[len(args)-1]
	if os.Getenv("ASR_FAKE_FFMPEG") == "copy" { // real-model test: input is already 16 kHz WAV
		os.WriteFile(fmt.Sprintf(pattern, 0), data, 0o600)
		return 0
	}
	n, _ := strconv.Atoi(os.Getenv("ASR_FAKE_SEGMENTS"))
	if n <= 0 {
		n = 1
	}
	for i := 0; i < n; i++ {
		seg := make([]byte, 4000)
		copy(seg[44:], fmt.Sprintf("%s part %d", strings.TrimSpace(string(data)), i+1))
		os.WriteFile(fmt.Sprintf(pattern, i), seg, 0o600)
	}
	os.WriteFile(fmt.Sprintf(pattern, n), make([]byte, 100), 0o600) // a sliver, must be skipped
	return 0
}
