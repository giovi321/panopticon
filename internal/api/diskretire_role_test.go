package api

import (
	"net/http"
	"testing"
)

func TestViewerCannotRetireADisk(t *testing.T) {
	rig := newChainRig(t, nil)
	if w := rig.do("sam", "POST", "/api/disks/disk-ser0001/retire"); w.Code != http.StatusForbidden {
		t.Fatalf("viewer: %d %s", w.Code, w.Body.String())
	}
	if w := rig.do("sam", "GET", "/api/disks/retired"); w.Code != http.StatusOK {
		t.Fatalf("viewer list: %d %s", w.Code, w.Body.String())
	}
	// The admin reaches the handler, which answers 503 without the service.
	if w := rig.do("alex", "POST", "/api/disks/disk-ser0001/retire"); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("admin: %d %s", w.Code, w.Body.String())
	}
}
