package webhost

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"log"
	"net/netip"
	"strings"
	"time"

	tls "github.com/refraction-networking/utls"
)

var tlsVersions = map[uint16]string{
	tls.VersionTLS10: "1.0",
	tls.VersionTLS11: "1.1",
	tls.VersionTLS12: "1.2",
	tls.VersionTLS13: "1.3",
}

type Tls struct {
	V                 string
	Alpn              string   `json:",omitempty" yaml:",omitempty"`
	Cipher            string   `json:",omitempty" yaml:",omitempty"`
	Issuer            string   `json:",omitempty" yaml:",omitempty"`
	NotBefore         string   `json:",omitempty" yaml:",omitempty"`
	NotAfter          string   `json:",omitempty" yaml:",omitempty"`
	Fingerprint       string   `json:",omitempty" yaml:",omitempty"`
	Chain             []string `json:",omitempty" yaml:",omitempty"`
	SelfSigned        bool     `json:",omitempty" yaml:",omitempty"`
	Untrusted         bool     `json:",omitempty" yaml:",omitempty"`
	HostnameMismatch  bool     `json:",omitempty" yaml:",omitempty"`
	HostnameUnchecked bool     `json:",omitempty" yaml:",omitempty"`
	San               []string
	Cn                string
}

func buildTlsInfo(ip netip.Addr, state tls.ConnectionState, sni string, randomHostname bool, rootCAs *x509.CertPool) *Tls {
	info := &Tls{
		V:      tlsVersions[state.Version],
		Alpn:   state.NegotiatedProtocol,
		Cipher: tls.CipherSuiteName(state.CipherSuite),
	}
	certs := state.PeerCertificates
	if len(certs) == 0 {
		return info
	}
	leaf := certs[0]
	now := time.Now().UTC()
	log.Println("webhost; ip: ", ip, "san: ", leaf.DNSNames, "cn: ", leaf.Subject.CommonName)
	info.Issuer = formatCertName(leaf.Issuer)
	if !leaf.NotBefore.IsZero() {
		info.NotBefore = leaf.NotBefore.UTC().Format(time.RFC3339)
	}
	if !leaf.NotAfter.IsZero() {
		info.NotAfter = leaf.NotAfter.UTC().Format(time.RFC3339)
	}
	if len(leaf.Raw) > 0 {
		sum := sha256.Sum256(leaf.Raw)
		info.Fingerprint = hex.EncodeToString(sum[:])
	}
	info.SelfSigned = isSelfSigned(certs)
	if !info.SelfSigned {
		info.Untrusted = isChainUntrusted(certs, now, rootCAs)
	}
	if randomHostname || sni == "" {
		info.HostnameUnchecked = true
	} else if leaf.VerifyHostname(sni) != nil {
		info.HostnameMismatch = true
	}
	if len(certs) > 1 {
		chain := make([]string, len(certs))
		for i, cert := range certs {
			chain[i] = formatCertName(cert.Subject)
		}
		info.Chain = chain
	}
	info.San = leaf.DNSNames
	info.Cn = leaf.Subject.CommonName
	return info
}

func formatCertName(name pkix.Name) string {
	cn := strings.TrimSpace(name.CommonName)
	org := ""
	if len(name.Organization) > 0 {
		org = strings.TrimSpace(name.Organization[0])
	}
	if cn != "" && org != "" && cn != org {
		return cn + " (" + org + ")"
	}
	return cmp.Or(cn, org)
}

func isSelfSigned(certs []*x509.Certificate) bool {
	if len(certs) != 1 {
		return false
	}
	leaf := certs[0]
	// CheckSignature verifies the raw cryptographic signature directly so leaf certs
	// without CA basic constraints or KeyUsageCertSign still count as self-signed.
	return bytes.Equal(leaf.RawSubject, leaf.RawIssuer) &&
		leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) == nil
}

func isChainUntrusted(certs []*x509.Certificate, now time.Time, roots *x509.CertPool) bool {
	leaf := certs[0]
	intermediates := x509.NewCertPool()
	for _, cert := range certs[1:] {
		intermediates.AddCert(cert)
	}
	verify := func(at time.Time) bool {
		_, err := leaf.Verify(x509.VerifyOptions{
			Roots:         roots,
			Intermediates: intermediates,
			CurrentTime:   at,
			KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		})
		_, sysRootsErr := errors.AsType[x509.SystemRootsError](err)
		return err == nil || sysRootsErr
	}
	if verify(now) {
		return false
	}
	if !leaf.NotBefore.IsZero() && !leaf.NotAfter.IsZero() && !leaf.NotAfter.Before(leaf.NotBefore) &&
		(now.Before(leaf.NotBefore) || now.After(leaf.NotAfter)) {
		return !verify(leaf.NotBefore.Add(leaf.NotAfter.Sub(leaf.NotBefore) / 2))
	}
	return true
}
