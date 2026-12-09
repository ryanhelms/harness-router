package broker

import "context"

// Client calls slots as one fixed plugin. The loader gives each plugin its
// own Client and never the *Broker, so a plugin cannot name another caller,
// such as the kernel. A Client cannot reach the Broker or the registry.
//
// Inside a handler, pass on the ctx the handler received: a ctx that
// carries another plugin's running handler is refused with ErrCaller.
type Client struct {
	b      *Broker
	plugin string
}

// For returns the Client that calls as plugin. Only the loader calls it.
// Calls from a plugin the registry does not know are refused with
// ErrCaller.
func (b *Broker) For(plugin string) *Client {
	return &Client{b: b, plugin: plugin}
}

// Plugin returns the plugin this Client calls as.
func (c *Client) Plugin() string { return c.plugin }

// Call is Broker.Call with the Client's plugin as caller.
func (c *Client) Call(ctx context.Context, slotID string, labels []Label, req any) ([]Reply, error) {
	return c.b.Call(ctx, c.plugin, slotID, labels, req)
}

// CallPlugin is Broker.CallPlugin with the Client's plugin as caller.
func (c *Client) CallPlugin(ctx context.Context, slotID, plugin string, labels []Label, req any) (Reply, error) {
	return c.b.CallPlugin(ctx, c.plugin, slotID, plugin, labels, req)
}
