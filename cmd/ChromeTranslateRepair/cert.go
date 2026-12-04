package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

type certificatePaths struct {
	RootCert string
	// RootKey, Cert and Key are legacy locations. The program no longer writes
	// any private key to disk; they are removed on startup/enable/disable.
	RootKey string
	Cert    string
	Key     string
}

// certificateBundle holds everything needed for one enabled session. The CA
// private key is deliberately not persisted: the CA is ephemeral and is created
// again (with a fresh key) the next time translation is enabled.
type certificateBundle struct {
	Paths    certificatePaths
	RootCert *x509.Certificate
	RootDER  []byte
	Leaf     tls.Certificate
}

func certPaths(dataDir string) certificatePaths {
	return certificatePaths{
		RootCert: filepath.Join(dataDir, "root-ca.pem"),
		RootKey:  filepath.Join(dataDir, "root-ca-key.pem"),
		Cert:     filepath.Join(dataDir, "server.pem"),
		Key:      filepath.Join(dataDir, "server-key.pem"),
	}
}

func randomSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 120)
	return rand.Int(rand.Reader, limit)
}

func writePEM(path, blockType string, der []byte) error {
	return writeFileAtomic(path, pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der}), 0600)
}

func generateRootCA() (*x509.Certificate, *ecdsa.PrivateKey, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, err
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, nil, nil, err
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: appName + " Local CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, nil, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := cert.CheckSignatureFrom(cert); err != nil {
		return nil, nil, nil, fmt.Errorf("根证书自签名校验失败：%w", err)
	}
	return cert, key, der, nil
}

func generateLeaf(root *x509.Certificate, rootKey *ecdsa.PrivateKey) (tls.Certificate, *x509.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	serial, err := randomSerial()
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "translate.googleapis.com"},
		DNSNames:     []string{"translate.googleapis.com", "translate-pa.googleapis.com"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(1, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, root, &key.PublicKey, rootKey)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	leaf, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	leafCert, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	if err := leafCert.CheckSignatureFrom(root); err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("叶子证书签名校验失败：%w", err)
	}
	return leaf, leafCert, nil
}

func readRootCertificateDER(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, fmt.Errorf("根证书文件 %s 不是 PEM CERTIFICATE", path)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("解析根证书文件 %s 失败：%w", path, err)
	}
	if !cert.IsCA {
		return nil, fmt.Errorf("根证书文件 %s 不是 CA 证书", path)
	}
	if err := cert.CheckSignatureFrom(cert); err != nil {
		return nil, fmt.Errorf("根证书文件 %s 不是有效自签名证书：%w", path, err)
	}
	return block.Bytes, nil
}

func removeLegacyPrivateKeys(paths certificatePaths) error {
	var errs []error
	for _, path := range []string{paths.RootKey, paths.Cert, paths.Key} {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			errs = append(errs, fmt.Errorf("移除旧证书文件 %s：%w", path, err))
		}
	}
	return errors.Join(errs...)
}

// PrepareCertificates creates an ephemeral CA and a leaf certificate for this
// session. Only the public root certificate is written to disk; the CA private
// key and the leaf private key stay in memory and are never persisted.
func PrepareCertificates(dataDir string) (*certificateBundle, error) {
	paths := certPaths(dataDir)
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return nil, err
	}
	if err := removeLegacyPrivateKeys(paths); err != nil {
		return nil, err
	}
	root, rootKey, rootDER, err := generateRootCA()
	if err != nil {
		return nil, fmt.Errorf("生成本地根证书失败：%w", err)
	}
	leaf, _, err := generateLeaf(root, rootKey)
	if err != nil {
		return nil, fmt.Errorf("生成域名证书失败：%w", err)
	}
	if err := writePEM(paths.RootCert, "CERTIFICATE", rootDER); err != nil {
		return nil, fmt.Errorf("写入根证书失败：%w", err)
	}
	return &certificateBundle{
		Paths:    paths,
		RootCert: root,
		RootDER:  rootDER,
		Leaf:     leaf,
	}, nil
}

func removeCertificateFiles(paths certificatePaths) {
	for _, path := range []string{paths.RootCert, paths.RootKey, paths.Cert, paths.Key} {
		_ = os.Remove(path)
	}
}

func RootThumbprint(der []byte) string {
	sum := sha1.Sum(der)
	return hex.EncodeToString(sum[:])
}

func (b *certificateBundle) Thumbprint() string {
	return RootThumbprint(b.RootDER)
}
