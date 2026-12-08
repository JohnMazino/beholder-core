// SPDX-License-Identifier: MIT

package state

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"strings"
	"time"
)

// EnsureCert loads the agent's self-signed certificate or generates one. It
// returns the certificate/key paths and the SHA-256 fingerprint the mobile app
// pins.
func (s *Store) EnsureCert(publicHost string, extraHosts ...string) (certFile, keyFile, fingerprint string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	certFile, keyFile = s.CertPath(), s.KeyPath()

	if certPEM, readErr := os.ReadFile(certFile); readErr == nil {
		if block, _ := pem.Decode(certPEM); block != nil {
			if cert, parseErr := x509.ParseCertificate(block.Bytes); parseErr == nil {
				return certFile, keyFile, fingerprintOf(cert.Raw), nil
			}
		}
	}

	certPEM, keyPEM, fp, genErr := generateSelfSigned(publicHost, extraHosts)
	if genErr != nil {
		return "", "", "", genErr
	}
	if err := writeFileAtomic(certFile, certPEM, 0o644); err != nil {
		return "", "", "", err
	}
	if err := writeFileAtomic(keyFile, keyPEM, 0o600); err != nil {
		return "", "", "", err
	}
	return certFile, keyFile, fp, nil
}

type CertDetails struct {
	Fingerprint string
	DNSNames    []string
	IPs         []string
	NotAfter    time.Time
}

func (s *Store) CertDetails() (CertDetails, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cert, err := s.readCertLocked()
	if err != nil {
		return CertDetails{}, err
	}
	details := CertDetails{
		Fingerprint: fingerprintOf(cert.Raw),
		DNSNames:    append([]string(nil), cert.DNSNames...),
		NotAfter:    cert.NotAfter,
	}
	for _, ip := range cert.IPAddresses {
		details.IPs = append(details.IPs, ip.String())
	}
	return details, nil
}

// CertCovers reports whether the current certificate contains every requested
// host (IP or DNS name).
func (s *Store) CertCovers(hosts ...string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	cert, err := s.readCertLocked()
	if err != nil {
		return false
	}
	return certCovers(cert, hosts)
}

// EnsureCertRegenerateIfNeeded is used before starting the TLS server. If the
// existing certificate does not cover the requested hosts, it is regenerated.
// The caller should warn that already-paired devices must pair again because
// the fingerprint changed.
func (s *Store) EnsureCertRegenerateIfNeeded(publicHost string, extraHosts ...string) (certFile, keyFile, fingerprint string, regenerated bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	certFile, keyFile = s.CertPath(), s.KeyPath()
	hosts := append([]string{publicHost}, extraHosts...)
	if cert, readErr := s.readCertLocked(); readErr == nil {
		if certCovers(cert, hosts) {
			return certFile, keyFile, fingerprintOf(cert.Raw), false, nil
		}
	}

	certPEM, keyPEM, fp, genErr := generateSelfSigned(publicHost, extraHosts)
	if genErr != nil {
		return "", "", "", false, genErr
	}
	if err := writeFileAtomic(certFile, certPEM, 0o644); err != nil {
		return "", "", "", false, err
	}
	if err := writeFileAtomic(keyFile, keyPEM, 0o600); err != nil {
		return "", "", "", false, err
	}
	return certFile, keyFile, fp, true, nil
}

// RegenerateCert forces a new certificate and returns its fingerprint.
func (s *Store) RegenerateCert(publicHost string, extraHosts ...string) (certFile, keyFile, fingerprint string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	certFile, keyFile = s.CertPath(), s.KeyPath()
	certPEM, keyPEM, fp, genErr := generateSelfSigned(publicHost, extraHosts)
	if genErr != nil {
		return "", "", "", genErr
	}
	if err := writeFileAtomic(certFile, certPEM, 0o644); err != nil {
		return "", "", "", err
	}
	if err := writeFileAtomic(keyFile, keyPEM, 0o600); err != nil {
		return "", "", "", err
	}
	return certFile, keyFile, fp, nil
}

func (s *Store) readCertLocked() (*x509.Certificate, error) {
	certPEM, err := os.ReadFile(s.CertPath())
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return nil, fmt.Errorf("invalid certificate PEM")
	}
	return x509.ParseCertificate(block.Bytes)
}

func certCovers(cert *x509.Certificate, hosts []string) bool {
	for _, host := range hosts {
		host = strings.TrimSuffix(strings.TrimSpace(host), ".")
		if host == "" {
			continue
		}
		if ip := net.ParseIP(host); ip != nil {
			found := false
			for _, existing := range cert.IPAddresses {
				if existing.Equal(ip) {
					found = true
					break
				}
			}
			if !found {
				return false
			}
			continue
		}
		found := false
		for _, existing := range cert.DNSNames {
			if strings.EqualFold(strings.TrimSuffix(existing, "."), host) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func generateSelfSigned(publicHost string, extraHosts []string) (certPEM, keyPEM []byte, fingerprint string, err error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, "", err
	}

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, nil, "", err
	}

	hostname, _ := os.Hostname()
	dnsNames := []string{"localhost"}
	if hostname != "" {
		dnsNames = append(dnsNames, hostname, hostname+".local")
	}
	ipAddresses := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}
	if ip := net.ParseIP(publicHost); ip != nil {
		ipAddresses = append(ipAddresses, ip)
	} else if publicHost != "" {
		dnsNames = append(dnsNames, publicHost)
	}
	for _, host := range extraHosts {
		if host == "" {
			continue
		}
		if ip := net.ParseIP(host); ip != nil {
			ipAddresses = append(ipAddresses, ip)
		} else {
			dnsNames = append(dnsNames, host)
		}
	}
	for _, ip := range localIPs() {
		ipAddresses = append(ipAddresses, ip)
	}
	dnsNames = uniqueStrings(dnsNames)
	ipAddresses = uniqueIPs(ipAddresses)

	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "beholder", Organization: []string{"beholder"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              dnsNames,
		IPAddresses:           ipAddresses,
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, &priv.PublicKey, priv)
	if err != nil {
		return nil, nil, "", err
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return nil, nil, "", err
	}

	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM, fingerprintOf(der), nil
}

func fingerprintOf(der []byte) string {
	sum := sha256.Sum256(der)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}

func localIPs() []net.IP {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var ips []net.IP
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok || ipNet.IP.IsLoopback() {
			continue
		}
		if v4 := ipNet.IP.To4(); v4 != nil {
			ips = append(ips, v4)
		}
	}
	return ips
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := values[:0]
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func uniqueIPs(values []net.IP) []net.IP {
	seen := make(map[string]bool, len(values))
	out := values[:0]
	for _, value := range values {
		if value == nil {
			continue
		}
		key := value.String()
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, value)
	}
	return out
}
