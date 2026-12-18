package selfupdate

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"math/bits"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed sigstore_trusted_root.json
var embeddedSigstoreTrustedRoot []byte

const expectedGitHubOIDCIssuer = "https://token.actions.githubusercontent.com"

var (
	oidFulcioIssuerV1   = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 57264, 1, 1}
	oidFulcioIssuerV2   = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 57264, 1, 8}
	oidFulcioSourceRepo = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 57264, 1, 12}

	defaultTrustOnce sync.Once
	defaultTrustRoot *attestationTrustRoot
	defaultTrustErr  error
)

type rekorKeyEntry struct {
	pub        any // *ecdsa.PublicKey or ed25519.PublicKey
	validStart time.Time
	validEnd   time.Time
}

type attestationTrustRoot struct {
	fulcioRoots            *x509.CertPool
	fulcioIntermediateDERs [][]byte
	rekorKeys              map[string]rekorKeyEntry
}

type trustedRootJSON struct {
	Tlogs                  []trustedTlogJSON `json:"tlogs"`
	CertificateAuthorities []trustedCAJSON   `json:"certificateAuthorities"`
}

type trustedTlogJSON struct {
	BaseURL   string `json:"baseUrl"`
	PublicKey struct {
		RawBytes   string `json:"rawBytes"`
		KeyDetails string `json:"keyDetails"`
		ValidFor   struct {
			Start string `json:"start"`
			End   string `json:"end"`
		} `json:"validFor"`
	} `json:"publicKey"`
	LogID struct {
		KeyID string `json:"keyId"`
	} `json:"logId"`
}

type trustedCAJSON struct {
	URI       string `json:"uri"`
	CertChain struct {
		Certificates []bundleCert `json:"certificates"`
	} `json:"certChain"`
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

func activeAttestationTrustRoot() (*attestationTrustRoot, error) {
	defaultTrustOnce.Do(func() {
		defaultTrustRoot, defaultTrustErr = loadSigstoreTrustRoot(embeddedSigstoreTrustedRoot)
	})
	if defaultTrustErr != nil {
		return nil, defaultTrustErr
	}
	return defaultTrustRoot, nil
}

func loadSigstoreTrustRoot(raw []byte) (*attestationTrustRoot, error) {
	trust := &attestationTrustRoot{
		fulcioRoots: x509.NewCertPool(),
		rekorKeys:   make(map[string]rekorKeyEntry),
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	docCount := 0
	for {
		var doc trustedRootJSON
		if err := dec.Decode(&doc); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("failed to parse sigstore trusted root: %w", err)
		}
		docCount++

		for _, ca := range doc.CertificateAuthorities {
			for _, c := range ca.CertChain.Certificates {
				der, err := base64.StdEncoding.DecodeString(c.RawBytes)
				if err != nil {
					continue
				}
				cert, err := x509.ParseCertificate(der)
				if err != nil {
					continue
				}
				if cert.IsCA && bytes.Equal(cert.RawIssuer, cert.RawSubject) {
					trust.fulcioRoots.AddCert(cert)
				} else if cert.IsCA {
					trust.fulcioIntermediateDERs = append(trust.fulcioIntermediateDERs, der)
				}
			}
		}

		for _, tl := range doc.Tlogs {
			keyIDBytes, err := base64.StdEncoding.DecodeString(tl.LogID.KeyID)
			if err != nil || len(keyIDBytes) == 0 {
				continue
			}
			pubDER, err := base64.StdEncoding.DecodeString(tl.PublicKey.RawBytes)
			if err != nil {
				continue
			}
			pub, err := x509.ParsePKIXPublicKey(pubDER)
			if err != nil {
				continue
			}
			switch pub.(type) {
			case *ecdsa.PublicKey, ed25519.PublicKey:
			default:
				continue
			}

			var entry rekorKeyEntry
			entry.pub = pub
			if tl.PublicKey.ValidFor.Start != "" {
				if t, err := time.Parse(time.RFC3339Nano, tl.PublicKey.ValidFor.Start); err == nil {
					entry.validStart = t.UTC()
				}
			}
			if tl.PublicKey.ValidFor.End != "" {
				if t, err := time.Parse(time.RFC3339Nano, tl.PublicKey.ValidFor.End); err == nil {
					entry.validEnd = t.UTC()
				}
			}
			trust.rekorKeys[hex.EncodeToString(keyIDBytes)] = entry
		}
	}

	if docCount == 0 {
		return nil, errors.New("sigstore trusted root is empty")
	}
	if len(trust.rekorKeys) == 0 {
		return nil, errors.New("sigstore trusted root contains no Rekor public keys")
	}
	return trust, nil
}

func (tr *attestationTrustRoot) buildIntermediatesPool(extraCerts []*x509.Certificate) *x509.CertPool {
	pool := x509.NewCertPool()
	for _, der := range tr.fulcioIntermediateDERs {
		if c, err := x509.ParseCertificate(der); err == nil {
			pool.AddCert(c)
		}
	}
	for _, c := range extraCerts {
		if c != nil {
			pool.AddCert(c)
		}
	}
	return pool
}

func verifyTlogEntries(entries []bundleTlogEntry, trust *attestationTrustRoot, leafCertDER, payloadBytes, dsseSigBytes []byte) (time.Time, error) {
	if len(entries) == 0 {
		return time.Time{}, errors.New("missing Rekor transparency log entries in attestation bundle")
	}

	var lastErr error
	for _, entry := range entries {
		ts, err := verifySingleTlogEntry(entry, trust, leafCertDER, payloadBytes, dsseSigBytes)
		if err == nil {
			return ts, nil
		}
		lastErr = err
	}
	return time.Time{}, fmt.Errorf("transparency log verification failed: %w", lastErr)
}

func verifySingleTlogEntry(entry bundleTlogEntry, trust *attestationTrustRoot, leafCertDER, payloadBytes, dsseSigBytes []byte) (time.Time, error) {
	keyIDBytes, err := base64.StdEncoding.DecodeString(entry.LogID.KeyID)
	if err != nil || len(keyIDBytes) == 0 {
		return time.Time{}, errors.New("invalid tlog keyId")
	}
	logIDHex := hex.EncodeToString(keyIDBytes)
	rekorKey, ok := trust.rekorKeys[logIDHex]
	if !ok {
		return time.Time{}, fmt.Errorf("untrusted Rekor log keyId %s", logIDHex)
	}

	integratedTimeInt, err := entry.IntegratedTime.Int64()
	if err != nil || integratedTimeInt <= 0 {
		return time.Time{}, errors.New("invalid tlog integratedTime")
	}
	integratedAt := time.Unix(integratedTimeInt, 0).UTC()
	if !rekorKey.validStart.IsZero() && integratedAt.Before(rekorKey.validStart) {
		return time.Time{}, fmt.Errorf("tlog integratedTime %s precedes Rekor key validity %s", integratedAt, rekorKey.validStart)
	}
	if !rekorKey.validEnd.IsZero() && integratedAt.After(rekorKey.validEnd) {
		return time.Time{}, fmt.Errorf("tlog integratedTime %s exceeds Rekor key validity %s", integratedAt, rekorKey.validEnd)
	}

	rawBody, err := base64.StdEncoding.DecodeString(entry.CanonicalizedBody)
	if err != nil || len(rawBody) == 0 {
		return time.Time{}, errors.New("invalid tlog canonicalizedBody")
	}
	if err := verifyTlogBodyBinding(rawBody, entry.KindVersion.Kind, leafCertDER, payloadBytes, dsseSigBytes); err != nil {
		return time.Time{}, err
	}

	proofVerified := false
	var proofErrs []string

	if entry.InclusionPromise != nil && entry.InclusionPromise.SignedEntryTimestamp != "" {
		logIndexInt, err := entry.LogIndex.Int64()
		if err != nil || logIndexInt < 0 {
			proofErrs = append(proofErrs, "invalid SET logIndex")
		} else if err := verifyRekorSET(rekorKey.pub, entry.CanonicalizedBody, integratedTimeInt, logIDHex, logIndexInt, entry.InclusionPromise.SignedEntryTimestamp); err != nil {
			proofErrs = append(proofErrs, err.Error())
		} else {
			proofVerified = true
		}
	}

	if !proofVerified && entry.InclusionProof != nil && entry.InclusionProof.Checkpoint != nil && entry.InclusionProof.Checkpoint.Envelope != "" {
		if err := verifyRekorInclusionProof(rekorKey.pub, entry.InclusionProof, rawBody); err != nil {
			proofErrs = append(proofErrs, err.Error())
		} else {
			proofVerified = true
		}
	}

	if !proofVerified {
		if len(proofErrs) > 0 {
			return time.Time{}, errors.New(strings.Join(proofErrs, "; "))
		}
		return time.Time{}, errors.New("tlog entry lacks verifiable SET or Merkle inclusion proof")
	}

	return integratedAt, nil
}

func verifyTlogBodyBinding(rawBody []byte, kindHint string, leafCertDER, payloadBytes, dsseSigBytes []byte) error {
	var base struct {
		Kind string          `json:"kind"`
		Spec json.RawMessage `json:"spec"`
	}
	if err := json.Unmarshal(rawBody, &base); err != nil {
		return fmt.Errorf("failed to parse tlog canonicalizedBody: %w", err)
	}
	kind := base.Kind
	if kind == "" {
		kind = kindHint
	}

	payloadSum := sha256.Sum256(payloadBytes)
	expectedPayloadHex := hex.EncodeToString(payloadSum[:])

	switch kind {
	case "dsse":
		var spec struct {
			PayloadHash struct {
				Algorithm string `json:"algorithm"`
				Value     string `json:"value"`
			} `json:"payloadHash"`
			Signatures []struct {
				Signature string `json:"signature"`
				Verifier  string `json:"verifier"`
			} `json:"signatures"`
		}
		if err := json.Unmarshal(base.Spec, &spec); err != nil {
			return fmt.Errorf("failed to parse dsse tlog spec: %w", err)
		}
		if !strings.EqualFold(spec.PayloadHash.Algorithm, "sha256") || !strings.EqualFold(spec.PayloadHash.Value, expectedPayloadHex) {
			return errors.New("tlog dsse payloadHash does not match bundle payload")
		}
		for _, s := range spec.Signatures {
			sigRaw, err := base64.StdEncoding.DecodeString(s.Signature)
			if err != nil || !bytes.Equal(sigRaw, dsseSigBytes) {
				continue
			}
			if verifierMatchesLeafCert(s.Verifier, leafCertDER) {
				return nil
			}
		}
		return errors.New("tlog dsse signatures do not bind bundle signature and certificate")

	case "intoto":
		var spec struct {
			Content struct {
				PayloadHash struct {
					Algorithm string `json:"algorithm"`
					Value     string `json:"value"`
				} `json:"payloadHash"`
				Envelope struct {
					Signatures []struct {
						Sig       string `json:"sig"`
						PublicKey string `json:"publicKey"`
					} `json:"signatures"`
				} `json:"envelope"`
			} `json:"content"`
		}
		if err := json.Unmarshal(base.Spec, &spec); err != nil {
			return fmt.Errorf("failed to parse intoto tlog spec: %w", err)
		}
		if !strings.EqualFold(spec.Content.PayloadHash.Algorithm, "sha256") || !strings.EqualFold(spec.Content.PayloadHash.Value, expectedPayloadHex) {
			return errors.New("tlog intoto payloadHash does not match bundle payload")
		}
		for _, s := range spec.Content.Envelope.Signatures {
			if !verifierMatchesLeafCert(s.PublicKey, leafCertDER) {
				continue
			}
			sigBytes1, err := base64.StdEncoding.DecodeString(s.Sig)
			if err != nil {
				continue
			}
			if bytes.Equal(sigBytes1, dsseSigBytes) {
				return nil
			}
			// intoto v0.0.2 stores the base64-encoded DSSE signature base64-encoded again
			if sigBytes2, err2 := base64.StdEncoding.DecodeString(string(sigBytes1)); err2 == nil && bytes.Equal(sigBytes2, dsseSigBytes) {
				return nil
			}
		}
		return errors.New("tlog intoto signatures do not bind bundle signature and certificate")

	default:
		return fmt.Errorf("unsupported tlog entry kind %q", kind)
	}
}

func verifierMatchesLeafCert(b64PEM string, leafCertDER []byte) bool {
	pemBytes, err := base64.StdEncoding.DecodeString(b64PEM)
	if err != nil {
		return false
	}
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return false
	}
	return bytes.Equal(block.Bytes, leafCertDER)
}

func verifyRekorSET(pub any, bodyB64 string, integratedTime int64, logIDHex string, logIndex int64, setB64 string) error {
	setSig, err := base64.StdEncoding.DecodeString(setB64)
	if err != nil {
		return errors.New("invalid base64 in signedEntryTimestamp")
	}

	canonical, err := json.Marshal(struct {
		Body           string `json:"body"`
		IntegratedTime int64  `json:"integratedTime"`
		LogID          string `json:"logID"`
		LogIndex       int64  `json:"logIndex"`
	}{
		Body:           bodyB64,
		IntegratedTime: integratedTime,
		LogID:          logIDHex,
		LogIndex:       logIndex,
	})
	if err != nil {
		return err
	}
	if !verifyRekorSignature(pub, canonical, setSig) {
		return errors.New("rekor SET signature verification failed")
	}
	return nil
}

func verifyRekorInclusionProof(pub any, proof *struct {
	LogIndex   json.Number `json:"logIndex"`
	RootHash   string      `json:"rootHash"`
	TreeSize   json.Number `json:"treeSize"`
	Hashes     []string    `json:"hashes"`
	Checkpoint *struct {
		Envelope string `json:"envelope"`
	} `json:"checkpoint"`
}, rawBody []byte) error {
	env := proof.Checkpoint.Envelope
	sep := strings.Index(env, "\n\n")
	if sep == -1 {
		return errors.New("invalid checkpoint envelope format")
	}
	noteBody := env[:sep]
	sigsSection := env[sep+2:]

	noteLines := strings.Split(noteBody, "\n")
	if len(noteLines) < 3 {
		return errors.New("checkpoint note body missing required lines")
	}
	cpTreeSize, err := strconv.ParseUint(strings.TrimSpace(noteLines[1]), 10, 64)
	if err != nil {
		return errors.New("invalid checkpoint tree size")
	}
	cpRootBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(noteLines[2]))
	if err != nil || len(cpRootBytes) != sha256.Size {
		return errors.New("invalid checkpoint root hash")
	}

	proofTreeSize, err := strconv.ParseUint(proof.TreeSize.String(), 10, 64)
	if err != nil || proofTreeSize != cpTreeSize {
		return errors.New("inclusion proof treeSize does not match checkpoint")
	}
	proofIndex, err := strconv.ParseUint(proof.LogIndex.String(), 10, 64)
	if err != nil || proofIndex >= proofTreeSize {
		return errors.New("invalid inclusion proof logIndex")
	}
	proofRootBytes, err := base64.StdEncoding.DecodeString(proof.RootHash)
	if err != nil || !bytes.Equal(proofRootBytes, cpRootBytes) {
		return errors.New("inclusion proof rootHash does not match checkpoint")
	}

	signedNote := []byte(noteBody + "\n")
	sigVerified := false
	for _, line := range strings.Split(sigsSection, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		lastSpace := strings.LastIndexByte(line, ' ')
		if lastSpace == -1 {
			continue
		}
		sigBlob, err := base64.StdEncoding.DecodeString(line[lastSpace+1:])
		if err != nil || len(sigBlob) <= 4 {
			continue
		}
		if verifyRekorSignature(pub, signedNote, sigBlob[4:]) {
			sigVerified = true
			break
		}
	}
	if !sigVerified {
		return errors.New("checkpoint note signature verification failed")
	}

	auditHashes := make([][]byte, len(proof.Hashes))
	for i, hB64 := range proof.Hashes {
		hBytes, err := base64.StdEncoding.DecodeString(hB64)
		if err != nil || len(hBytes) != sha256.Size {
			return fmt.Errorf("invalid inclusion proof hash at index %d", i)
		}
		auditHashes[i] = hBytes
	}

	leafHash := hashRFC6962Leaf(rawBody)
	computedRoot, err := rootFromInclusionProof(proofIndex, proofTreeSize, leafHash, auditHashes)
	if err != nil {
		return err
	}
	if !bytes.Equal(computedRoot, cpRootBytes) {
		return errors.New("merkle inclusion proof root hash mismatch")
	}
	return nil
}

func verifyRekorSignature(pub any, msg, sig []byte) bool {
	switch k := pub.(type) {
	case *ecdsa.PublicKey:
		digest := sha256.Sum256(msg)
		return ecdsa.VerifyASN1(k, digest[:], sig)
	case ed25519.PublicKey:
		return ed25519.Verify(k, msg, sig)
	default:
		return false
	}
}

func hashRFC6962Leaf(data []byte) []byte {
	h := sha256.New()
	h.Write([]byte{0x00})
	h.Write(data)
	return h.Sum(nil)
}

func hashRFC6962Node(left, right []byte) []byte {
	h := sha256.New()
	h.Write([]byte{0x01})
	h.Write(left)
	h.Write(right)
	return h.Sum(nil)
}

func rootFromInclusionProof(index, size uint64, leafHash []byte, proof [][]byte) ([]byte, error) {
	if index >= size {
		return nil, errors.New("leaf index out of bounds for tree size")
	}
	if size == 1 && len(proof) == 0 {
		return leafHash, nil
	}
	inner := bits.Len64(index ^ (size - 1))
	border := bits.OnesCount64(index >> uint(inner))
	if len(proof) != inner+border {
		return nil, fmt.Errorf("unexpected inclusion proof length %d (want %d)", len(proof), inner+border)
	}

	fn := index
	sn := size - 1
	r := leafHash
	for _, h := range proof[:inner] {
		if fn&1 == 1 || fn == sn {
			r = hashRFC6962Node(h, r)
			for fn != 0 && fn&1 == 0 {
				fn >>= 1
				sn >>= 1
			}
		} else {
			r = hashRFC6962Node(r, h)
		}
		fn >>= 1
		sn >>= 1
	}
	for _, h := range proof[inner:] {
		r = hashRFC6962Node(h, r)
	}
	return r, nil
}

func verifyFulcioExtensions(cert *x509.Certificate, repo string) error {
	var issuer string
	var sourceRepoURI string

	for _, ext := range cert.Extensions {
		switch {
		case ext.Id.Equal(oidFulcioIssuerV2):
			var s string
			if rest, err := asn1.Unmarshal(ext.Value, &s); err == nil && len(rest) == 0 {
				issuer = s
			}
		case ext.Id.Equal(oidFulcioIssuerV1) && issuer == "":
			issuer = string(ext.Value)
		case ext.Id.Equal(oidFulcioSourceRepo):
			var s string
			if rest, err := asn1.Unmarshal(ext.Value, &s); err == nil && len(rest) == 0 {
				sourceRepoURI = s
			}
		}
	}

	if issuer != expectedGitHubOIDCIssuer {
		return fmt.Errorf("signing certificate OIDC issuer %q does not match %q", issuer, expectedGitHubOIDCIssuer)
	}
	if sourceRepoURI != "" && repo != "" {
		expectedSourceRepo := "https://github.com/" + strings.Trim(repo, "/")
		if !strings.EqualFold(sourceRepoURI, expectedSourceRepo) {
			return fmt.Errorf("signing certificate source repository %q does not match %q", sourceRepoURI, expectedSourceRepo)
		}
	}
	return nil
}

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

// VerifyBundle checks a release against the embedded production trust roots.
func VerifyBundle(raw []byte, repo, workflow, digest string) error {
	trust, err := activeAttestationTrustRoot()
	if err != nil {
		return err
	}
	return trust.VerifyBundle(raw, repo, workflow, digest)
}

// NewVerifier loads a pinned Sigstore trust document for offline verification.
func NewVerifier(raw []byte) (func([]byte, string, string, string) error, error) {
	trust, err := loadSigstoreTrustRoot(raw)
	if err != nil {
		return nil, err
	}
	return trust.VerifyBundle, nil
}

func (trust *attestationTrustRoot) VerifyBundle(bundleRaw []byte, repo, pinnedWorkflow, actualSHA string) error {
	var bundle sigstoreBundle
	if err := json.Unmarshal(bundleRaw, &bundle); err != nil {
		return fmt.Errorf("failed to parse sigstore bundle: %w", err)
	}

	var certBytes []byte
	var extraCerts []*x509.Certificate
	if bundle.VerificationMaterial != nil {
		if bundle.VerificationMaterial.Certificate != nil && bundle.VerificationMaterial.Certificate.RawBytes != "" {
			b, err := base64.StdEncoding.DecodeString(bundle.VerificationMaterial.Certificate.RawBytes)
			if err == nil {
				certBytes = b
			}
		} else if bundle.VerificationMaterial.X509CertificateChain != nil && len(bundle.VerificationMaterial.X509CertificateChain.Certificates) > 0 {
			b, err := base64.StdEncoding.DecodeString(bundle.VerificationMaterial.X509CertificateChain.Certificates[0].RawBytes)
			if err == nil {
				certBytes = b
			}
			for _, extra := range bundle.VerificationMaterial.X509CertificateChain.Certificates[1:] {
				if eb, err := base64.StdEncoding.DecodeString(extra.RawBytes); err == nil {
					if ec, err := x509.ParseCertificate(eb); err == nil {
						extraCerts = append(extraCerts, ec)
					}
				}
			}
		}
	}
	if len(certBytes) == 0 {
		return errors.New("missing certificate in attestation verification material")
	}

	cert, err := x509.ParseCertificate(certBytes)
	if err != nil {
		return fmt.Errorf("failed to parse certificate: %w", err)
	}

	// Verify signer workflow identity strictly in certificate Subject Alternative Name (SAN) URIs.
	// In Sigstore Fulcio certificates for GitHub Actions provenance, the SAN URI format is:
	// https://github.com/<owner>/<repo>/<workflow_path>@<ref>
	// We strictly anchor the scheme, host, and workflow path before any '@' ref delimiter.
	cleanedPinnedWorkflow := strings.Trim(pinnedWorkflow, "/")
	expectedURI := "https://github.com/" + cleanedPinnedWorkflow
	expectedPath := "/" + cleanedPinnedWorkflow

	workflowMatched := false
	for _, u := range cert.URIs {
		if u == nil {
			continue
		}
		if u.Scheme != "https" || !strings.EqualFold(u.Host, "github.com") {
			continue
		}
		if u.User != nil || u.Port() != "" || u.RawQuery != "" || u.Fragment != "" {
			continue
		}

		raw := u.String()
		if idx := strings.Index(raw, "@"); idx != -1 {
			if idx == len(raw)-1 {
				continue
			}
			raw = raw[:idx]
		}

		path := u.Path
		if idx := strings.Index(path, "@"); idx != -1 {
			path = path[:idx]
		}

		if raw == expectedURI && path == expectedPath {
			workflowMatched = true
			break
		}
	}
	if !workflowMatched {
		return fmt.Errorf("signing certificate does not match expected signer workflow %q", pinnedWorkflow)
	}

	pubKey, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok {
		return fmt.Errorf("unsupported public key type in certificate: %T", cert.PublicKey)
	}

	if bundle.DSSEEnvelope == nil || len(bundle.DSSEEnvelope.Signatures) == 0 {
		return errors.New("missing DSSE envelope or signatures in bundle")
	}
	if bundle.DSSEEnvelope.PayloadType != "application/vnd.in-toto+json" {
		return fmt.Errorf("unexpected DSSE payloadType %q", bundle.DSSEEnvelope.PayloadType)
	}

	payloadBytes, err := base64.StdEncoding.DecodeString(bundle.DSSEEnvelope.Payload)
	if err != nil {
		return fmt.Errorf("failed to decode DSSE payload: %w", err)
	}
	sigBytes, err := base64.StdEncoding.DecodeString(bundle.DSSEEnvelope.Signatures[0].Sig)
	if err != nil {
		return fmt.Errorf("failed to decode DSSE signature: %w", err)
	}

	pae := []byte(fmt.Sprintf("DSSEv1 %d %s %d ", len(bundle.DSSEEnvelope.PayloadType), bundle.DSSEEnvelope.PayloadType, len(payloadBytes)))
	pae = append(pae, payloadBytes...)
	paeHash := sha256.Sum256(pae)

	verifiedSig := ecdsa.VerifyASN1(pubKey, paeHash[:], sigBytes)
	if !verifiedSig && len(sigBytes) == 64 {
		r := new(big.Int).SetBytes(sigBytes[:32])
		s := new(big.Int).SetBytes(sigBytes[32:])
		verifiedSig = ecdsa.Verify(pubKey, paeHash[:], r, s)
	}
	if !verifiedSig {
		return errors.New("cryptographic signature verification failed")
	}

	integratedAt, err := verifyTlogEntries(bundle.VerificationMaterial.TlogEntries, trust, certBytes, payloadBytes, sigBytes)
	if err != nil {
		return err
	}

	intermediates := trust.buildIntermediatesPool(extraCerts)
	if _, err := cert.Verify(x509.VerifyOptions{
		Roots:         trust.fulcioRoots,
		Intermediates: intermediates,
		CurrentTime:   integratedAt,
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning},
	}); err != nil {
		return fmt.Errorf("signing certificate chain verification failed: %w", err)
	}

	if err := verifyFulcioExtensions(cert, repo); err != nil {
		return err
	}

	var stmt inTotoStatement
	if err := json.Unmarshal(payloadBytes, &stmt); err != nil {
		return fmt.Errorf("failed to parse in-toto statement: %w", err)
	}
	if stmt.Type != "https://in-toto.io/Statement/v1" && stmt.Type != "https://in-toto.io/Statement/v0.1" {
		return fmt.Errorf("unexpected in-toto statement type %q", stmt.Type)
	}
	if stmt.PredicateType != "https://slsa.dev/provenance/v1" && stmt.PredicateType != "https://slsa.dev/provenance/v0.2" {
		return fmt.Errorf("unexpected attestation predicateType %q", stmt.PredicateType)
	}

	digestMatched := false
	for _, subj := range stmt.Subject {
		if strings.EqualFold(subj.Digest["sha256"], actualSHA) {
			digestMatched = true
			break
		}
	}
	if !digestMatched {
		return fmt.Errorf("attestation statement subject digests do not match binary sha256 %s", actualSHA)
	}

	return nil
}

// verifyAttestationGate verifies build provenance of the downloaded binary.
// Verification fails closed: any mismatch or missing attestation blocks the update unless skipped explicitly.
