package session

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/andyjmorgan/outpost/internal/host/fence"
)

// FolderCheck returns the check session.start makes of a new session's folder: it must exist,
// be a directory, and not be one the fence keeps every client out of (the agent's own state).
// Outside home is allowed, as the files methods allow it with allowOutsideHome: where a
// session works is its owner's choice. The folder comes back cleaned.
func FolderCheck(f *fence.Fence) func(string) (string, error) {
	return func(p string) (string, error) {
		p = filepath.Clean(p)
		if f != nil {
			if _, err := f.Resolve(p, true); err != nil {
				return "", &Error{Code: "forbidden", Message: "A session cannot work in " + p + ": no client may reach it.", Reason: "protected"}
			}
		}
		st, err := os.Stat(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return "", &Error{Code: "invalid", Message: "The folder " + p + " does not exist on this machine.", Reason: "folderMissing"}
		case err != nil:
			return "", &Error{Code: "invalid", Message: fmt.Sprintf("The folder %s cannot be used: %v", p, err), Reason: "folderUnreadable"}
		case !st.IsDir():
			return "", &Error{Code: "invalid", Message: p + " is a file, not a folder.", Reason: "notAFolder"}
		}
		return p, nil
	}
}

// AttachmentCheck returns the check made of each file a message names as an image: an absolute
// path, and not one the fence keeps every client out of (the agent's own state, which holds the
// machine's key). The adapters read these files and send them to the model, so a caller with the
// files scope could otherwise read through a session what files.read refuses it. Outside home is
// allowed, as it is for a session's folder.
func AttachmentCheck(f *fence.Fence) func(string) error {
	return func(p string) error {
		if !filepath.IsAbs(p) {
			return &Error{Code: "invalid", Message: "An attached image needs its full path on this machine: " + p}
		}
		if f != nil {
			if _, err := f.Resolve(p, true); err != nil {
				return &Error{Code: "forbidden", Message: "The file " + p + " cannot be attached: no client may reach it.", Reason: "protected"}
			}
		}
		return nil
	}
}
