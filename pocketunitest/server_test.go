package pocketunitest_test

import (
	"context"
	"testing"

	"github.com/onprs/PocketUni/pocketunitest"
)

func TestPocketUniTestHelper(t *testing.T) {
	srv := pocketunitest.NewServer(t, &pocketunitest.State{})
	client := pocketunitest.NewLoggedInClient(t, srv.URL)
	user, err := client.CurrentUser(context.Background())
	if err != nil || user.ID != 1001 {
		t.Fatalf("CurrentUser failed: %v %+v", err, user)
	}
}
