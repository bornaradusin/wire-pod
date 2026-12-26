package sdkapp

// Custom face overlay (WallyOS 1.3.7, feature "face_overlay"): the robot page uploads a 184x96 JPEG, wire-pod keeps
// it per robot, and the robot fetches it (GET /api-sdk/face_overlay_image) while his face overlay is "custom".

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kercre123/wire-pod/chipper/pkg/webguard"
)

const (
	faceOverlayDir     = "./face-overlays"
	faceOverlayMaxSize = 256 * 1024 // the robot refuses bigger files
	faceOverlayW       = 184        // his screen
	faceOverlayH       = 96
)

func init() {
	webguard.ExemptRobotPath("/api-sdk/face_overlay_image") // the robot fetches it without the key
}

func faceOverlayPath(esn string) string {
	return filepath.Join(faceOverlayDir, strings.ToLower(esn)+".jpg")
}

func hasFaceOverlayImage(esn string) bool {
	if !wallySerialRe.MatchString(esn) {
		return false
	}
	st, err := os.Stat(faceOverlayPath(esn))
	return err == nil && st.Size() > 0
}

// checkFaceOverlay: a baseline or progressive JPEG of exactly 184x96 that decodes completely
func checkFaceOverlay(b []byte) error {
	if len(b) == 0 {
		return errors.New("the file is empty")
	}
	if len(b) > faceOverlayMaxSize {
		return errors.New("the picture is too big (at most 256 KB)")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || format != "jpeg" {
		return errors.New("the picture must be a JPEG (.jpg)")
	}
	if cfg.Width != faceOverlayW || cfg.Height != faceOverlayH {
		return errors.New("the picture must be 184 x 96 pixels (it is " + strconv.Itoa(cfg.Width) + " x " + strconv.Itoa(cfg.Height) + ")")
	}
	if _, err := jpeg.Decode(bytes.NewReader(b)); err != nil {
		return errors.New("the JPEG is damaged")
	}
	return nil
}

// POST /api-sdk/face_overlay_upload?serial=ESN, body: the JPEG (Content-Type image/jpeg). Saves it, turns his face
// overlay to "custom", answers with the robot settings.
func faceOverlayUploadHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		haErr(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	// a non-form content type: other web pages can't send this from a visitor's browser
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "image/jpeg" {
		haErr(w, http.StatusUnsupportedMediaType, "the picture must be a JPEG (.jpg)")
		return
	}
	esn, ok := haKnownRobot(r.URL.Query().Get("serial"))
	if !ok || !wallySerialRe.MatchString(esn) {
		haErr(w, http.StatusNotFound, "unknown robot")
		return
	}
	if !hasFeature(wallyReport(esn), "face_overlay") {
		haErr(w, http.StatusBadRequest, "this robot doesn't have face overlays (needs WallyOS 1.3.7 or later)")
		return
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, faceOverlayMaxSize+1))
	if err != nil {
		haErr(w, http.StatusBadRequest, "couldn't read the picture")
		return
	}
	if err := checkFaceOverlay(b); err != nil {
		haErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := os.MkdirAll(faceOverlayDir, 0755); err != nil {
		haErr(w, http.StatusInternalServerError, "couldn't save the picture")
		return
	}
	tmp := faceOverlayPath(esn) + ".tmp"
	if err := os.WriteFile(tmp, b, 0644); err != nil {
		haErr(w, http.StatusInternalServerError, "couldn't save the picture")
		return
	}
	if err := os.Rename(tmp, faceOverlayPath(esn)); err != nil {
		os.Remove(tmp)
		haErr(w, http.StatusInternalServerError, "couldn't save the picture")
		return
	}
	custom := "custom"
	if err := applySettings(esn, settingsChange{FaceOverlay: &custom}); err != nil {
		haErr(w, http.StatusBadGateway, "saved, but couldn't tell the robot: "+err.Error())
		return
	}
	haJSON(w, http.StatusOK, robotSettings(esn))
}

// GET /api-sdk/face_overlay_image?serial=ESN (from the robot): the uploaded picture, 404 if none. Honours
// If-Modified-Since, so the robot only downloads a new one.
func faceOverlayImageHandler(w http.ResponseWriter, r *http.Request) {
	esn := strings.ToLower(r.URL.Query().Get("serial"))
	if !wallySerialRe.MatchString(esn) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	f, err := os.Open(faceOverlayPath(esn))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeContent(w, r, "overlay.jpg", st.ModTime(), f)
}
