//go:build pm_update_test

package update

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"net/http"
	"time"
)

var testReleaseURL, testCert, testPublicKey string

func ServingClient() *Client {
	if testReleaseURL == "" {
		return NewClient()
	}
	c := Embedded()
	c.PublicKey = testPublicKey
	cert, err := base64.StdEncoding.DecodeString(testCert)
	if err != nil {
		panic(err)
	}
	parsed, err := x509.ParseCertificate(cert)
	if err != nil {
		panic(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(parsed)
	return newClient(c, testReleaseURL, &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool}, TLSHandshakeTimeout: 10 * time.Second, DisableCompression: true,
	})
}
