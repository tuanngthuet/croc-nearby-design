package nearby

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
)

type identityRecord struct {
	Certificate []byte `json:"certificate"`
	PrivateKey  []byte `json:"private_key"`
}

func (identity Identity) Encode() ([]byte, error) {
	key, err := x509.MarshalPKCS8PrivateKey(identity.certificate.PrivateKey)
	if err != nil {
		return nil, err
	}
	return json.Marshal(identityRecord{Certificate: identity.certificate.Certificate[0], PrivateKey: key})
}

func DecodeIdentity(data []byte) (Identity, error) {
	var record identityRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return Identity{}, errors.New("invalid Nearby identity record")
	}
	cert, err := tls.X509KeyPair(
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: record.Certificate}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: record.PrivateKey}),
	)
	if err != nil {
		return Identity{}, errors.New("invalid Nearby identity key pair")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return Identity{}, errors.New("invalid Nearby identity certificate")
	}
	cert.Leaf = leaf
	return Identity{certificate: cert, Fingerprint: fingerprint(leaf)}, nil
}
