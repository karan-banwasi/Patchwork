package selfupdate

import "testing"

func TestSelfUpdate_EmbeddedTrustedRoot(t *testing.T) {
	trust, err := loadSigstoreTrustRoot(embeddedSigstoreTrustedRoot)
	if err != nil {
		t.Fatalf("failed to load embedded sigstore trusted root: %v", err)
	}
	if len(trust.rekorKeys) == 0 {
		t.Fatal("expected embedded sigstore trusted root to contain Rekor keys")
	}
	if len(trust.fulcioIntermediateDERs) == 0 {
		t.Fatal("expected embedded sigstore trusted root to contain Fulcio intermediates")
	}
}
