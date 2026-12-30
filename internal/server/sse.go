package server

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/logging"
)

type logEntry = logging.Entry

const (
	subscriberBuffer = 256
	pingEvery        = 15 * time.Second
	writeTimeout     = 10 * time.Second
)

// getEvents streams events to the page (docs/api.md, "Events").
func (s *Server) getEvents(w http.ResponseWriter, r *http.Request) error {
	sub := s.opts.Events.Subscribe(subscriberBuffer)
	defer sub.Close()
	s.pages.Add(1)
	defer s.pages.Add(-1)

	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	bw := bufio.NewWriter(w)

	flush := func() bool {
		rc.SetWriteDeadline(time.Now().Add(writeTimeout))
		return bw.Flush() == nil && rc.Flush() == nil
	}
	hello, _ := json.Marshal(map[string]any{"run": s.opts.Events.Run(), "seq": sub.Seq()})
	fmt.Fprintf(bw, "retry: 2000\n\nid: %d\nevent: hello\ndata: %s\n\n", sub.Seq(), hello)
	if !flush() {
		return nil
	}
	ping := time.NewTicker(pingEvery)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return nil
		case <-ping.C:
			bw.WriteString(": ping\n\n")
			if !flush() {
				return nil
			}
		case ev, open := <-sub.C():
			if !open {
				// Fell behind: tell the page to reload, then end the stream.
				fmt.Fprint(bw, "event: resync\ndata: {}\n\n")
				flush()
				return nil
			}
			writeEvent(bw, ev)
			// Send whatever else is already waiting in the same write.
			for drained := false; !drained; {
				select {
				case ev, open := <-sub.C():
					if !open {
						drained = true
						break
					}
					writeEvent(bw, ev)
				default:
					drained = true
				}
			}
			if !flush() {
				return nil
			}
		}
	}
}

func writeEvent(bw *bufio.Writer, ev events.Event) {
	fmt.Fprintf(bw, "id: %d\nevent: %s\ndata: %s\n\n", ev.Seq, ev.Type, ev.Data)
}

func isHTTPS(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}
