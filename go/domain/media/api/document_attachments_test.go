package api

import (
	"strings"
	"testing"
)

func TestAttachmentOwnershipAndUnchangedReferences(t *testing.T) {
	mime, other := "text/plain", "application/pdf"
	const prefix = "/api/media/private?key="
	f := DocumentAttachment{Name: strings.Repeat("a", 250), URL: prefix + "private%2Fdocuments%2Fowner%2Fid%2Ffile", MimeType: &mime, SizeBytes: 10 << 20}
	owners := []string{"other", "owner"}
	if !f.Valid(owners, nil) || f.Valid(owners[:1], nil) {
		t.Fatal("owner scope")
	}
	for name, change := range map[string]func(*DocumentAttachment){
		"blank name": func(x *DocumentAttachment) { x.Name = " " }, "long name": func(x *DocumentAttachment) { x.Name += "x" },
		"empty URL": func(x *DocumentAttachment) { x.URL = "" }, "missing type": func(x *DocumentAttachment) { x.MimeType = nil },
		"empty": func(x *DocumentAttachment) { x.SizeBytes = 0 }, "too large": func(x *DocumentAttachment) { x.SizeBytes++ },
	} {
		x := f
		change(&x)
		if x.Valid(owners, []DocumentAttachment{x}) {
			t.Error(name)
		}
	}
	for _, url := range []string{"https://example.invalid", prefix + "%", prefix + "private/../owner/id/file", prefix + "private/documents/owner/file", prefix + "public/documents/owner/id/file", prefix + "private/avatars/owner/id/file"} {
		x := f
		x.URL = url
		if x.Valid(owners, nil) {
			t.Error(url)
		}
	}
	for _, change := range []func(*DocumentAttachment){
		func(x *DocumentAttachment) { x.Name = "changed" }, func(x *DocumentAttachment) { x.URL = "different" }, func(x *DocumentAttachment) { x.MimeType = nil }, func(x *DocumentAttachment) { x.MimeType = &other }, func(x *DocumentAttachment) { x.SizeBytes-- },
	} {
		old := f
		change(&old)
		if f.Valid(nil, []DocumentAttachment{old}) || !f.Valid(nil, []DocumentAttachment{old, f}) {
			t.Errorf("reference comparison failed for %+v", old)
		}
	}
}
