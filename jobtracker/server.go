package main

import (
	"bytes"
	"net/http"
	"time"
)

// Handlers often write their reply while holding the account lock. Sending it
// only after they return keeps a slow or stalled visitor from holding that lock
// and stopping everyone else.
func bufferReplies(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := &bufferedReply{header: w.Header(), status: http.StatusOK}
		next.ServeHTTP(reply, r)
		w.WriteHeader(reply.status)
		if reply.shared != nil {
			w.Write(reply.shared)
			return
		}
		w.Write(reply.body.Bytes())
	})
}

type bufferedReply struct {
	header http.Header
	body   bytes.Buffer
	shared []byte // The whole reply, kept elsewhere. See writeShared.
	status int
	wrote  bool
}

func (b *bufferedReply) Header() http.Header { return b.header }

func (b *bufferedReply) WriteHeader(status int) {
	if !b.wrote {
		b.status, b.wrote = status, true
	}
}

func (b *bufferedReply) Write(p []byte) (int, error) {
	b.wrote = true
	return b.body.Write(p)
}

// writeShared replies with bytes that many visitors get, such as a whole list,
// without a copy for each of them. The bytes must never change.
func writeShared(w http.ResponseWriter, body []byte) {
	inner := w
	if recorder, ok := inner.(*statusRecorder); ok {
		inner = recorder.ResponseWriter
	}
	if reply, ok := inner.(*bufferedReply); ok && reply.body.Len() == 0 {
		reply.shared, reply.wrote = body, true
		return
	}
	w.Write(body)
}

func newServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr: addr, Handler: bufferReplies(handler),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      2 * time.Minute, // Testing Telegram can take a minute.
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    32 << 10,
	}
}
