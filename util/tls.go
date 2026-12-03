package util

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
)

func NewTLSConfig(CABundle []byte) (*tls.Config, error) {
	if len(CABundle) == 0 {
		return &tls.Config{}, nil
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(CABundle) {
		return nil, errors.New("failed to append CA bundle to cert pool")
	}
	return &tls.Config{RootCAs: pool}, nil
}

func NewHTTPClient(insecure bool, CABundle []byte) (*http.Client, error) {
	if !insecure && len(CABundle) == 0 {
		return &http.Client{}, nil
	}
	tlsConfig, err := NewTLSConfig(CABundle)
	if err != nil {
		return nil, err
	}
	tlsConfig.InsecureSkipVerify = insecure
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = tlsConfig
	return &http.Client{Transport: transport}, nil
}
