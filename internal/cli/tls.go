package cli

import (
	"crypto/x509"
	"fmt"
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
