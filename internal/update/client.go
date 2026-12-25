//go:build !pm_update_test

package update

func ServingClient() *Client { return NewClient() }
