package server

import (
	"testing"

	"github.com/1-Million-Club/one-million-backend/internal/api/appapi"
)

// Every app operation is either public on purpose or takes a token we know.
// A misspelt scheme in api/app.yaml would leave an operation with neither.
func TestTokenKinds_CoverEveryOperation(t *testing.T) {
	spec, err := appapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	public := map[string]bool{"requestotp": true, "verifyotp": true, "refreshtokens": true}
	claim := map[string]bool{"getclaim": true, "confirmclaim": true, "disputeclaim": true}

	kinds := tokenKinds(spec)
	if len(kinds) < 20 {
		t.Fatalf("only %d operations found", len(kinds))
	}
	for op, a := range kinds {
		switch {
		case public[op]:
			if !a.public {
				t.Errorf("%s should be public", op)
			}
		case a.public:
			t.Errorf("%s is public but isn't on the list", op)
		case len(a.kinds) != 1:
			t.Errorf("%s accepts %v, want exactly one token kind", op, a.kinds)
		case claim[op] && a.kinds[0] != "claim":
			t.Errorf("%s should take a claim token, takes %s", op, a.kinds[0])
		case !claim[op] && a.kinds[0] != "member":
			t.Errorf("%s should take a member token, takes %s", op, a.kinds[0])
		}
	}
}
