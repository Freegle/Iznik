package auth

import "testing"

func TestSignInProofIsForOneMember(t *testing.T) {
	t.Setenv("JWT_SECRET", "a-secret")
	proof := SignInProof(12)
	if proof == "" || !ValidSignInProof(12, proof) {
		t.Fatal("a member's own proof is valid")
	}
	if ValidSignInProof(13, proof) || ValidSignInProof(12, "") || ValidSignInProof(12, proof+"0") {
		t.Fatal("nothing else is")
	}

	t.Setenv("JWT_SECRET", "another-secret")
	if ValidSignInProof(12, proof) {
		t.Fatal("a proof made with another secret is not valid")
	}

	t.Setenv("JWT_SECRET", "")
	if SignInProof(12) != "" || ValidSignInProof(12, "") || ValidSignInProof(12, proof) {
		t.Fatal("with no secret there are no proofs")
	}
}
