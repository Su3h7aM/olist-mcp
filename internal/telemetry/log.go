package telemetry

import (
	"io"
	"log/slog"
)

// NewLogger returns the logger of the gateway, which writes JSON lines
// (D0038). It writes each error value as its description (see Describe), so
// that no package can put the text of an error into the log by mistake.
func NewLogger(w io.Writer, level slog.Leveler) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Value.Kind() == slog.KindAny {
				if err, ok := a.Value.Any().(error); ok {
					a.Value = slog.StringValue(Describe(err))
				}
			}
			return a
		},
	}))
}
