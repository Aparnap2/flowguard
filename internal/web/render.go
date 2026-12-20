package web

import (
	"bytes"
	"context"
	"fmt"
	"io"

	"github.com/a-h/templ"
)

// renderComponent renders a templ component into an intermediate buffer so a
// rendering error cannot emit a half-written response or corrupt headers.
func renderComponent(ctx context.Context, w io.Writer, component templ.Component) error {
	var buf bytes.Buffer
	if err := component.Render(ctx, &buf); err != nil {
		return fmt.Errorf("render component: %w", err)
	}
	if _, err := w.Write(buf.Bytes()); err != nil {
		return fmt.Errorf("write rendered component: %w", err)
	}
	return nil
}
