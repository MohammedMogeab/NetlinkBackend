package store_test

import (
	"context"
	"testing"

	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// A package can be corrected after it has been created.
//
// Until UpdatePackage existed it could not be, and that is how a ten-minute
// re-login interval survived six weeks on a live package: there was no way
// to change it short of an UPDATE run by hand against production.
func TestAPackageCanBeCorrectedAfterItIsCreated(t *testing.T) {
	a, _ := admin(t)
	ctx := context.Background()

	pkg, err := a.CreatePackage(ctx, staffActor(t), store.NewPackage{
		NameAR: "اختبار", Price: 1000, ValiditySeconds: 86400,
		UploadBPS: 1_000_000, DownloadBPS: 1_000_000,
		SessionTimeoutSeconds: i64(600),
	})
	if err != nil {
		t.Fatal(err)
	}

	after, err := a.UpdatePackage(ctx, staffActor(t), pkg.ID, store.PackageEdit{
		SessionTimeoutSeconds: store.OptionalInt64{Set: true},
	})
	if err != nil {
		t.Fatalf("correcting the package failed: %v", err)
	}
	if after.SessionTimeoutSeconds != nil {
		t.Errorf("session timeout = %v, want nil (the server default)",
			*after.SessionTimeoutSeconds)
	}
}

// Sending one field must not reset the others.
//
// The shape that would break this is a request struct of plain values: the
// first PATCH carrying only a name would silently zero the speeds, the
// validity and the limits, and the package would still look fine in a list.
func TestEditingOneFieldLeavesTheRestAlone(t *testing.T) {
	a, _ := admin(t)
	ctx := context.Background()

	pkg, err := a.CreatePackage(ctx, staffActor(t), store.NewPackage{
		NameAR: "واحد غيغا", NameEN: "1 GB", Price: 20000,
		ValiditySeconds: 15 * 86400,
		UploadBPS:       2_000_000, DownloadBPS: 4_000_000,
		DataBytes: i64(1 << 30),
	})
	if err != nil {
		t.Fatal(err)
	}

	name := "واحد غيغا — معدّل"
	after, err := a.UpdatePackage(ctx, staffActor(t), pkg.ID, store.PackageEdit{
		NameAR: &name,
	})
	if err != nil {
		t.Fatal(err)
	}

	switch {
	case after.NameAR != name:
		t.Errorf("nameAr = %q, want %q", after.NameAR, name)
	case after.NameEN != "1 GB":
		t.Errorf("nameEn = %q, want it untouched", after.NameEN)
	case after.Price != 20000:
		t.Errorf("price = %d, want it untouched", after.Price)
	case after.ValiditySeconds != 15*86400:
		t.Errorf("validity = %d, want it untouched", after.ValiditySeconds)
	case after.UploadBPS != 2_000_000 || after.DownloadBPS != 4_000_000:
		t.Errorf("speeds = %d/%d, want them untouched", after.UploadBPS, after.DownloadBPS)
	case after.DataBytes == nil || *after.DataBytes != 1<<30:
		t.Errorf("data limit = %v, want it untouched", after.DataBytes)
	}
}

// null means unlimited; absent means leave alone. The whole reason
// OptionalInt64 exists is that one pointer cannot say both.
func TestNullMeansUnlimitedAndAbsentMeansUnchanged(t *testing.T) {
	a, _ := admin(t)
	ctx := context.Background()

	pkg, err := a.CreatePackage(ctx, staffActor(t), store.NewPackage{
		NameAR: "اختبار", Price: 1000, ValiditySeconds: 86400,
		UploadBPS: 1_000_000, DownloadBPS: 1_000_000,
		DataBytes: i64(5 << 30), TimeSeconds: i64(3600),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Data goes unlimited. Time is not mentioned at all.
	after, err := a.UpdatePackage(ctx, staffActor(t), pkg.ID, store.PackageEdit{
		DataBytes: store.OptionalInt64{Set: true, Value: nil},
	})
	if err != nil {
		t.Fatal(err)
	}

	if after.DataBytes != nil {
		t.Errorf("data limit = %v, want nil — null was sent", *after.DataBytes)
	}
	if after.TimeSeconds == nil || *after.TimeSeconds != 3600 {
		t.Errorf("time limit = %v, want 3600 — it was never mentioned", after.TimeSeconds)
	}
}

// Zero is not unlimited, and an edit must refuse it for the same reason a
// create does: a package with a zero data limit sells and then lets nobody
// online.
func TestAnEditCannotCreateWhatACreateWouldRefuse(t *testing.T) {
	a, _ := admin(t)
	ctx := context.Background()

	pkg, err := a.CreatePackage(ctx, staffActor(t), store.NewPackage{
		NameAR: "اختبار", Price: 1000, ValiditySeconds: 86400,
		UploadBPS: 1_000_000, DownloadBPS: 1_000_000,
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		edit store.PackageEdit
	}{
		{"zero data limit", store.PackageEdit{
			DataBytes: store.OptionalInt64{Set: true, Value: i64(0)}}},
		{"zero validity", store.PackageEdit{ValiditySeconds: i64(0)}},
		{"zero download", store.PackageEdit{DownloadBPS: i64(0)}},
		{"empty Arabic name", store.PackageEdit{NameAR: strptr("")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := a.UpdatePackage(ctx, staffActor(t), pkg.ID, tc.edit); err == nil {
				t.Error("accepted an edit that CreatePackage would have refused")
			}
		})
	}
}

func strptr(s string) *string { return &s }
