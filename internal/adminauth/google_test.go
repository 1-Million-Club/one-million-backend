package adminauth

import "testing"

func TestGoogleVerifier_Refuses(t *testing.T) {
	if _, err := (GoogleVerifier{}).Verify(t.Context(), "anything"); err == nil {
		t.Error("verified with no client ID")
	}
	v := GoogleVerifier{ClientID: "test-client.apps.googleusercontent.com"}
	for _, tok := range []string{"", "not-a-jwt", "a.b.c"} {
		if _, err := v.Verify(t.Context(), tok); err == nil {
			t.Errorf("accepted %q", tok)
		}
	}
}
