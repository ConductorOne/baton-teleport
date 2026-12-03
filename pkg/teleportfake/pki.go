package teleportfake

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"path/filepath"
	"time"

	"github.com/gravitational/teleport/api/identityfile"
	"golang.org/x/crypto/ssh"
)

const (
	identityName = "fake-bot"
	certValidity = time.Hour
)

type keyPair struct {
	cert    *x509.Certificate
	key     *ecdsa.PrivateKey
	certPEM []byte
	keyPEM  []byte
}

type certKind int

const (
	kindCA certKind = iota
	kindServer
	kindClient
)

func newCert(commonName string, kind certKind, parent *keyPair) (*keyPair, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		return nil, err
	}

	now := time.Now()
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: commonName},
		NotBefore:             now.Add(-certValidity),
		NotAfter:              now.Add(certValidity),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}

	switch kind {
	case kindCA:
		template.IsCA = true
		template.KeyUsage |= x509.KeyUsageCertSign
	case kindServer:
		template.DNSNames = []string{"localhost", "teleport.cluster.local"}
		template.IPAddresses = []net.IP{net.IPv4(127, 0, 0, 1)}
		template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	case kindClient:
		template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	}

	signer := &keyPair{cert: template, key: key}
	if parent != nil {
		signer = parent
	}

	der, err := x509.CreateCertificate(rand.Reader, template, signer.cert, &key.PublicKey, signer.key)
	if err != nil {
		return nil, err
	}

	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}

	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}

	return &keyPair{
		cert:    cert,
		key:     key,
		certPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		keyPEM:  pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
	}, nil
}

func writeIdentityFile(dir string, ca, client *keyPair) (string, error) {
	sshCAKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", err
	}

	sshCA, err := ssh.NewSignerFromKey(sshCAKey)
	if err != nil {
		return "", err
	}

	clientPub, err := ssh.NewPublicKey(&client.key.PublicKey)
	if err != nil {
		return "", err
	}

	sshCert := &ssh.Certificate{
		Key:             clientPub,
		CertType:        ssh.UserCert,
		ValidPrincipals: []string{identityName},
		ValidBefore:     uint64(time.Now().Add(certValidity).Unix()), //nolint:gosec // positive timestamp
	}
	if err := sshCert.SignCert(rand.Reader, sshCA); err != nil {
		return "", err
	}

	sshCAEntry := fmt.Sprintf("@cert-authority * %s", ssh.MarshalAuthorizedKey(sshCA.PublicKey()))
	path := filepath.Join(dir, "identity")
	err = identityfile.Write(&identityfile.IdentityFile{
		PrivateKey: client.keyPEM,
		Certs: identityfile.Certs{
			SSH: ssh.MarshalAuthorizedKey(sshCert),
			TLS: client.certPEM,
		},
		CACerts: identityfile.CACerts{
			TLS: [][]byte{ca.certPEM},
			SSH: [][]byte{[]byte(sshCAEntry)},
		},
	}, path)
	if err != nil {
		return "", err
	}

	return path, nil
}
