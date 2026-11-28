package api

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/jpeg"

	// Registers the decoders. JPEG and PNG only: those are what
	// expo-image-manipulator produces, and every format added here is another
	// parser reachable from an unauthenticated-sized request body.
	_ "image/jpeg"
	_ "image/png"
)

// Profile photos.
//
// ─── The one rule ────────────────────────────────────────────────────────
//
// What a customer uploads is never what the server stores, and never what
// another customer is served. The image is decoded and encoded again, and the
// output of the encoder is the only thing that is kept.
//
// That does three things at once:
//
//   - A file that does not decode is not an image, whatever its name or
//     Content-Type claimed. Rejected before it is stored.
//   - Anything hidden in the container — a payload after the image data, a
//     polyglot that is also valid HTML or a script — does not survive
//     re-encoding, because only the pixels are carried across.
//   - EXIF is discarded. EXIF carries GPS coordinates, and customers
//     photograph themselves at home.
//
// The third is the one nobody asks for and everybody wants.
const (
	// What the phone is asked to produce. expo-image-manipulator resizes to
	// this before upload, so the usual request body is around six kilobytes
	// rather than the four megabytes a camera produces — which matters more
	// than it looks on a Yemeni mobile link, where the difference is between
	// an upload that completes and one that times out twice and is abandoned.
	avatarEdge = 192

	// Generous against the above, because a third-party client, an older app
	// build, or a slightly different encoder should not be refused for being
	// a few pixels out. Well under anything that could be a decompression
	// bomb: 512x512 is a quarter of a megapixel.
	maxAvatarEdge = 512

	// The ceiling on the request body. A correct client sends ~6 kB. This is
	// three hundred times that and still small enough that reading it into
	// memory is uninteresting.
	maxAvatarUpload = 2 << 20 // 2 MiB

	// What the encoder may produce. The column has the same ceiling as a
	// CHECK constraint, deliberately: this one can be bypassed by a future
	// code path, that one cannot.
	maxAvatarStored = 64 << 10 // 64 KiB

	// Visibly lossy only if you go looking, at 192 pixels.
	avatarQuality = 78
)

var (
	errAvatarNotAnImage = errors.New("not a decodable image")
	errAvatarTooLarge   = errors.New("image dimensions are too large")
	errAvatarTooHeavy   = errors.New("re-encoded image is larger than allowed")
)

// reencodeAvatar turns whatever was uploaded into the JPEG that will be
// stored, or refuses.
func reencodeAvatar(raw []byte) ([]byte, error) {
	return reencodeImage(raw, maxAvatarEdge, maxAvatarEdge*maxAvatarEdge,
		avatarQuality, maxAvatarStored)
}

// avatarDataURI is what the app receives as ApiUser.avatarUrl.
//
// A data URI rather than a link to an endpoint, so the photo arrives inside
// the profile response the app already fetches on every cold start. The
// alternative is a second request — and the comment on alertsResponse makes
// the argument already: a second round trip is a second thing that can fail,
// for customers who are frequently on no connection at all.
//
// It also means the avatar is in whatever cache already holds the profile,
// so it is there when there is no network at all.
//
// Empty string when there is no photo, so the field is omitted by omitempty
// rather than sent as a URI for nothing.
func avatarDataURI(jpegBytes []byte) string {
	if len(jpegBytes) == 0 {
		return ""
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jpegBytes)
}

// ─── Support screenshots ─────────────────────────────────────────────────
//
// Same rule as above, different numbers. A customer attaching a screenshot to
// a support ticket is showing somebody an error message, so it has to stay
// readable — 192 pixels would make the thing he is complaining about
// illegible, which defeats the attachment.
//
// The re-encode matters more here than for an avatar, not less. A support
// screenshot is opened by a member of staff in a dashboard, so a file that is
// secretly something else is being handed to an internal tool rather than to
// another customer. Decoding and re-encoding means what staff open is an
// image the server produced.
const (
	// A phone screenshot is TALL. 1080x2400 is the ordinary Android case, and
	// an edge limit chosen while thinking about width rejects every one of
	// them — which is exactly what 1440 did, with a 422 and "please check
	// what you entered", on the first real screenshot anybody attached.
	//
	// So the edge limit is only a guard against absurd aspect ratios, and the
	// real bound is on total pixels, which is what actually decides how much
	// memory decoding costs. 4 MP comfortably fits 1080x2400 (2.6 MP) and a
	// long scrolling capture, and refuses a 3000x3000 decompression bomb.
	maxScreenshotEdge   = 4096
	maxScreenshotPixels = 4_000_000

	// What the phone is asked to send, and the ceiling on the request body.
	maxScreenshotUpload = 3 << 20 // 3 MiB

	// What may be stored. Roughly a full-page screenshot at quality 70.
	maxScreenshotStored = 400 << 10 // 400 KiB

	// Lower than the avatar's, because the picture is larger and the detail
	// that matters is text, which survives this comfortably.
	screenshotQuality = 70
)

// reencodeScreenshot turns an uploaded screenshot into the JPEG that will be
// stored, or refuses. See reencodeAvatar; this differs only in its limits.
func reencodeScreenshot(raw []byte) ([]byte, error) {
	return reencodeImage(raw, maxScreenshotEdge, maxScreenshotPixels,
		screenshotQuality, maxScreenshotStored)
}

// reencodeImage is the shared body of both.
//
// Split out when screenshots were added, rather than copied: the three things
// the re-encode exists for — refusing what does not decode, dropping whatever
// was in the container but not in the pixels, and discarding EXIF with its
// GPS — are the same for every image the server accepts, and a second copy is
// a second place for one of them to be forgotten.
func reencodeImage(raw []byte, maxEdge, maxPixels, quality, maxStored int) ([]byte, error) {
	if len(raw) == 0 {
		return nil, errAvatarNotAnImage
	}

	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, errAvatarNotAnImage
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, errAvatarNotAnImage
	}
	// Both, and both before any pixel is allocated: the edge keeps the shape
	// sane, the pixel count keeps the memory bounded.
	if cfg.Width > maxEdge || cfg.Height > maxEdge {
		return nil, errAvatarTooLarge
	}
	if cfg.Width*cfg.Height > maxPixels {
		return nil, errAvatarTooLarge
	}

	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, errAvatarNotAnImage
	}

	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, errAvatarNotAnImage
	}
	if out.Len() > maxStored {
		return nil, errAvatarTooHeavy
	}
	return out.Bytes(), nil
}

// screenshotDataURI is what the dashboard receives for a ticket attachment.
func screenshotDataURI(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b)
}
