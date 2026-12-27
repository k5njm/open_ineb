package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"time"
)

func collectLocalIPs() []net.IP {
	seen := map[string]bool{}
	var ips []net.IP
	add := func(ip net.IP) {
		if ip == nil {
			return
		}
		if v4 := ip.To4(); v4 != nil {
			ip = v4
		}
		k := ip.String()
		if !seen[k] {
			seen[k] = true
			ips = append(ips, ip)
		}
	}
	add(net.ParseIP("127.0.0.1"))
	add(net.ParseIP("192.168.7.1"))
	add(net.ParseIP("10.66.0.1"))
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP != nil {
				if v4 := ipn.IP.To4(); v4 != nil {
					add(v4)
				}
			}
		}
	}
	return ips
}

func certCoversIPs(cert tls.Certificate, want []net.IP) bool {
	if len(cert.Certificate) == 0 {
		return false
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return false
	}
	if time.Until(leaf.NotAfter) < 24*time.Hour {
		return false
	}
	have := map[string]bool{}
	for _, ip := range leaf.IPAddresses {
		have[ip.String()] = true
	}
	for _, ip := range want {
		if !have[ip.String()] {
			return false
		}
	}
	return true
}

// loadOrCreateSelfSignedCert returns a cached or freshly generated ECDSA P-256
// self-signed certificate covering localhost, beni, and all current local IPv4 addresses.
// This unlocks browser Secure Context APIs (WebCodecs VideoDecoder) over LAN HTTPS.
func loadOrCreateSelfSignedCert(certPath, keyPath string) (tls.Certificate, error) {
	ips := collectLocalIPs()
	if certPath != "" && keyPath != "" {
		if cert, err := tls.LoadX509KeyPair(certPath, keyPath); err == nil && certCoversIPs(cert, ips) {
			return cert, nil
		}
	}

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return tls.Certificate{}, err
	}

	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "Beni Studio Local",
			Organization: []string{"Beni Studio"},
		},
		NotBefore:             now.Add(-1 * time.Hour),
		NotAfter:              now.Add(365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{"localhost", "beni", "beni.local"},
		IPAddresses:           ips,
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return tls.Certificate{}, err
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return tls.Certificate{}, err
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})

	if certPath != "" && keyPath != "" {
		_ = os.WriteFile(certPath, certPEM, 0644)
		_ = os.WriteFile(keyPath, keyPEM, 0600)
	}
	return tls.X509KeyPair(certPEM, keyPEM)
}
