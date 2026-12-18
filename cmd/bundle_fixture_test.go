package cmd

// Independent wire fixtures used by CLI tests to exercise the production decoder.
import (
	"encoding/asn1"
	"encoding/json"
)

const expectedGitHubOIDCIssuer = "https://token.actions.githubusercontent.com"

var oidFulcioIssuerV2 = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 57264, 1, 8}
var oidFulcioSourceRepo = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 57264, 1, 12}

type sigstoreBundle struct {
	MediaType            string                 `json:"mediaType"`
	VerificationMaterial *bundleVerificationMat `json:"verificationMaterial"`
	DSSEEnvelope         *dsseEnvelope          `json:"dsseEnvelope"`
}

type bundleVerificationMat struct {
	Certificate          *bundleCert       `json:"certificate"`
	X509CertificateChain *bundleCertChain  `json:"x509CertificateChain"`
	TlogEntries          []bundleTlogEntry `json:"tlogEntries"`
}

type bundleCert struct {
	RawBytes string `json:"rawBytes"`
}

type bundleCertChain struct {
	Certificates []bundleCert `json:"certificates"`
}

type dsseEnvelope struct {
	Payload     string          `json:"payload"`
	PayloadType string          `json:"payloadType"`
	Signatures  []dsseSignature `json:"signatures"`
}

type dsseSignature struct {
	KeyID string `json:"keyid"`
	Sig   string `json:"sig"`
}

type inTotoStatement struct {
	Type          string          `json:"_type"`
	Subject       []inTotoSubject `json:"subject"`
	PredicateType string          `json:"predicateType"`
}

type inTotoSubject struct {
	Name   string            `json:"name"`
	Digest map[string]string `json:"digest"`
}

type bundleTlogEntry struct {
	LogIndex json.Number `json:"logIndex"`
	LogID    struct {
		KeyID string `json:"keyId"`
	} `json:"logId"`
	KindVersion struct {
		Kind    string `json:"kind"`
		Version string `json:"version"`
	} `json:"kindVersion"`
	IntegratedTime   json.Number `json:"integratedTime"`
	InclusionPromise *struct {
		SignedEntryTimestamp string `json:"signedEntryTimestamp"`
	} `json:"inclusionPromise"`
	InclusionProof *struct {
		LogIndex   json.Number `json:"logIndex"`
		RootHash   string      `json:"rootHash"`
		TreeSize   json.Number `json:"treeSize"`
		Hashes     []string    `json:"hashes"`
		Checkpoint *struct {
			Envelope string `json:"envelope"`
		} `json:"checkpoint"`
	} `json:"inclusionProof"`
	CanonicalizedBody string `json:"canonicalizedBody"`
}
