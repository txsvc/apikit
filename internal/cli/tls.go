package cli

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
)

// systemCertPool returns the certificate authorities the system trusts. A
// system whose pool cannot be loaded gives an empty one, so that the CA file
// alone is trusted there.
func systemCertPool() *x509.CertPool {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		return x509.NewCertPool()
	}
	return pool
}

// buildTrustPool returns the certificate authorities of base together with
// every certificate of the PEM file caFile. base itself is not changed.
//
// The error is "cannot read CA file <path>: <reason>" when the file cannot
// be read, and "CA file <path> contains no PEM certificate" when it holds
// none.
func buildTrustPool(base *x509.CertPool, caFile string) (*x509.CertPool, error) {
	data, err := os.ReadFile(caFile)
	if err != nil {
		reason := err.Error()
		// os.ReadFile repeats the path in its error; keep the reason alone.
		if pathErr, ok := err.(*os.PathError); ok {
			reason = pathErr.Err.Error()
		}
		return nil, fmt.Errorf("cannot read CA file %s: %s", caFile, reason)
	}

	pool := base.Clone()
	if !pool.AppendCertsFromPEM(data) {
		return nil, fmt.Errorf("CA file %s contains no PEM certificate", caFile)
	}
	return pool, nil
}

// usesTLS reports whether requests to endpointURL are sent over TLS.
func usesTLS(endpointURL string) bool {
	const scheme = "https://"
	return len(endpointURL) >= len(scheme) && strings.EqualFold(endpointURL[:len(scheme)], scheme)
}

// caTrustPool returns the certificate authorities to verify the server of
// endpointURL with: the system's and those of caFile. It returns nil, for
// the system's authorities alone, when no CA file is set or the endpoint is
// not an https one; the file is not opened then.
func caTrustPool(endpointURL, caFile string) (*x509.CertPool, error) {
	if caFile == "" || !usesTLS(endpointURL) {
		return nil, nil
	}
	return buildTrustPool(systemCertPool(), caFile)
}

// trustingHTTPClient returns the HTTP client to send requests to
// endpointURL with. When a CA file is set and the endpoint is an https one,
// the client verifies the server's certificate against the system's
// authorities and those of the file; otherwise it is http.DefaultClient.
// The error is that of an unusable CA file.
func trustingHTTPClient(endpointURL, caFile string) (*http.Client, error) {
	pool, err := caTrustPool(endpointURL, caFile)
	if err != nil {
		return nil, err
	}
	if pool == nil {
		return http.DefaultClient, nil
	}

	// A copy of the default transport, so that proxies, timeouts and HTTP/2
	// behave as they do without a CA file.
	var transport *http.Transport
	if def, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = def.Clone()
	} else {
		transport = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	if transport.TLSClientConfig == nil {
		transport.TLSClientConfig = &tls.Config{}
	}
	transport.TLSClientConfig.RootCAs = pool
	return &http.Client{Transport: transport}, nil
}

// untrustedCertificateError returns the error "server certificate is not
// trusted: <endpoint_url>: <reason>" when err is a failed verification of
// the server's certificate during the TLS handshake: an unknown authority,
// an expired certificate, a name that does not match. It returns nil for
// every other error.
func untrustedCertificateError(endpointURL string, err error) error {
	var certErr *tls.CertificateVerificationError
	if !errors.As(err, &certErr) {
		return nil
	}
	reason := certErr.Error()
	if certErr.Err != nil {
		reason = certErr.Err.Error()
	}
	return fmt.Errorf("server certificate is not trusted: %s: %s", endpointURL, reason)
}
