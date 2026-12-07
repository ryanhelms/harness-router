package egress

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/config"
	"io"
	"strings"
)

// A loopback Ollama server can front cloud-only models. Inspect the installed
// manifest without sending any prompt before routing a private inference.
func (c *Client) VerifyLocal(ctx context.Context, m config.Model) error {
	if !m.Local || !config.IsLoopback(m.URL) {
		return errors.New("private inference requires direct local endpoint")
	}
	if m.Protocol != "ollama" {
		return nil
	}
	resp, e := c.Post(ctx, m, "/api/show", O{"model": m.Model})
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return errors.New("cannot verify installed Ollama model")
	}
	var v struct {
		RemoteHost  string         `json:"remote_host"`
		RemoteModel string         `json:"remote_model"`
		ModelInfo   map[string]any `json:"model_info"`
		Modelfile   string         `json:"modelfile"`
	}
	if e = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&v); e != nil {
		return e
	}
	if v.RemoteHost != "" || v.RemoteModel != "" || len(v.ModelInfo) == 0 || strings.Contains(strings.ToLower(v.Modelfile), "\nremotehost ") {
		return errors.New("Ollama model is remote or not installed locally")
	}
	return nil
}
