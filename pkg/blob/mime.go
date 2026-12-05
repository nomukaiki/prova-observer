package blob

import (
	"mime"
	"path"
	"strings"
)

// Evidence file types that Go's built-in table and minimal container images may lack.
var evidenceTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".avif": "image/avif", ".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm", ".mov": "video/quicktime",
	".log": "text/plain", ".txt": "text/plain", ".json": "application/json", ".har": "application/json",
	".pdf": "application/pdf", ".zip": "application/zip",
}

// ContentTypeFor guesses a media type from a file name, or "".
func ContentTypeFor(name string) string {
	ext := strings.ToLower(path.Ext(name))
	if t, ok := evidenceTypes[ext]; ok {
		return t
	}
	return mime.TypeByExtension(ext)
}
