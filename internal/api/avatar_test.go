package api

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

// The re-encode is the security of the whole feature, so it is the part with
// tests. Everything else about a profile photo is a database row.

func pngOf(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 0x40, A: 0xff})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func TestAPNGBecomesAJPEG(t *testing.T) {
	out, err := reencodeAvatar(pngOf(avatarEdge, avatarEdge))
	if err != nil {
		t.Fatalf("a valid png was refused: %v", err)
	}

	if _, err := jpeg.Decode(bytes.NewReader(out)); err != nil {
		t.Errorf("the output is not a decodable JPEG: %v", err)
	}
}

// The point of the exercise. Whatever arrives, what is stored is the
// encoder's output — so anything that was in the container and not in the
// pixels is gone, EXIF and its GPS coordinates included.
func TestWhatIsStoredIsNotWhatWasSent(t *testing.T) {
	in := pngOf(avatarEdge, avatarEdge)

	out, err := reencodeAvatar(in)
	if err != nil {
		t.Fatal(err)
	}

	if bytes.Equal(in, out) {
		t.Fatal("the uploaded bytes were stored unchanged")
	}
	if bytes.HasPrefix(out, []byte("\x89PNG")) {
		t.Error("the output is still a PNG, so it was not re-encoded")
	}
}

// A file that does not decode is not an image, whatever it claimed to be.
func TestSomethingThatIsNotAnImageIsRefused(t *testing.T) {
	for _, tc := range []struct {
		name string
		body []byte
	}{
		{"empty", nil},
		{"text", []byte("this is not a photograph")},
		{"a lie about the header", append([]byte("\x89PNG\r\n\x1a\n"), []byte("and then rubbish")...)},
		{"html", []byte("<script>alert(1)</script>")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := reencodeAvatar(tc.body); err == nil {
				t.Error("accepted something that is not an image")
			}
		})
	}
}

// Dimensions are checked from the header before the pixels are allocated, so
// a file claiming to be enormous costs a few bytes to refuse rather than
// gigabytes to discover.
func TestAnEnormousImageIsRefusedBeforeItIsDecoded(t *testing.T) {
	_, err := reencodeAvatar(pngOf(maxAvatarEdge+1, 10))
	if err != errAvatarTooLarge {
		t.Errorf("want errAvatarTooLarge, got %v", err)
	}
}

// The usual photo must land well under the column's CHECK constraint. If this
// starts failing, the quality or the edge has moved and the database will
// begin refusing writes that the API accepted — which surfaces as a 500 on
// save rather than as anything a customer could act on.
func TestAnOrdinaryPhotoIsComfortablyUnderTheLimit(t *testing.T) {
	out, err := reencodeAvatar(pngOf(avatarEdge, avatarEdge))
	if err != nil {
		t.Fatal(err)
	}

	if len(out) > maxAvatarStored {
		t.Fatalf("re-encoded to %d bytes, over the %d limit", len(out), maxAvatarStored)
	}
	if len(out) > maxAvatarStored/2 {
		t.Errorf("re-encoded to %d bytes, uncomfortably close to the %d limit",
			len(out), maxAvatarStored)
	}
}

func TestNoPhotoMeansNoDataURI(t *testing.T) {
	if got := avatarDataURI(nil); got != "" {
		t.Errorf("want empty so omitempty drops the field, got %q", got)
	}
}

func TestADataURIIsWhatTheAppCanRender(t *testing.T) {
	out, err := reencodeAvatar(pngOf(avatarEdge, avatarEdge))
	if err != nil {
		t.Fatal(err)
	}

	uri := avatarDataURI(out)
	if !strings.HasPrefix(uri, "data:image/jpeg;base64,") {
		t.Fatalf("not a data URI expo-image will render: %.40q", uri)
	}
}

// ─── Support screenshots ─────────────────────────────────────────────────

// The shape that broke it in the field. A phone screenshot is TALL — the
// emulator and every Android handset produce 1080x2400 — and the first
// version limited every edge to 1440, so a real screenshot came back 422
// "please check what you entered" the first time anybody attached one.
func TestARealPhoneScreenshotIsAccepted(t *testing.T) {
	if _, err := reencodeScreenshot(pngOf(1080, 2400)); err != nil {
		t.Fatalf("a 1080x2400 phone screenshot was refused: %v", err)
	}
}

// But the memory bound still has to hold, and it is the pixel count that
// decides it, not any single edge.
func TestADecompressionBombIsStillRefused(t *testing.T) {
	if _, err := reencodeScreenshot(pngOf(3000, 3000)); err != errAvatarTooLarge {
		t.Errorf("want errAvatarTooLarge for 9 megapixels, got %v", err)
	}
}

// The point of a screenshot is that somebody can read what it shows, so the
// limits have to be the screenshot's and not the avatar's.
func TestAPhoneScreenshotIsAccepted(t *testing.T) {
	out, err := reencodeScreenshot(pngOf(1080, 1200))
	if err != nil {
		t.Fatalf("an ordinary phone screenshot was refused: %v", err)
	}
	if len(out) > maxScreenshotStored {
		t.Errorf("re-encoded to %d bytes, over the %d limit", len(out), maxScreenshotStored)
	}
}

// The same picture must be refused as an avatar, or the two sets of limits
// have collapsed into one and the split was pointless.
func TestTheSameScreenshotIsTooBigForAnAvatar(t *testing.T) {
	if _, err := reencodeAvatar(pngOf(1080, 1200)); err != errAvatarTooLarge {
		t.Errorf("want errAvatarTooLarge, got %v", err)
	}
}

// Everything the avatar re-encode refuses, this refuses too — they are one
// implementation, and this is the test that says so.
func TestAScreenshotThatIsNotAnImageIsRefused(t *testing.T) {
	for _, body := range [][]byte{
		nil,
		[]byte("<html><script>alert(1)</script>"),
		append([]byte("\x89PNG\r\n\x1a\n"), []byte("rubbish")...),
	} {
		if _, err := reencodeScreenshot(body); err == nil {
			t.Errorf("accepted %.20q as a screenshot", body)
		}
	}
}

// What is stored is the encoder's output, so EXIF and anything else hiding in
// the container is gone — which matters more here than for an avatar, because
// a member of staff opens this one in an internal dashboard.
func TestAStoredScreenshotIsNotTheUploadedBytes(t *testing.T) {
	in := pngOf(800, 600)

	out, err := reencodeScreenshot(in)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(in, out) {
		t.Fatal("the uploaded bytes were stored unchanged")
	}
	if bytes.HasPrefix(out, []byte("\x89PNG")) {
		t.Error("still a PNG, so it was not re-encoded")
	}
}

func TestNoScreenshotMeansNoDataURI(t *testing.T) {
	if got := screenshotDataURI(nil); got != "" {
		t.Errorf("want empty so omitempty drops the field, got %q", got)
	}
}
