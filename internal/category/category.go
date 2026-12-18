// Package category sorts downloads into IDM-style groups by file type.
package category

import (
	"path/filepath"
	"strings"
)

type Category string

const (
	Video      Category = "Video"
	Music      Category = "Music"
	Images     Category = "Images"
	Documents  Category = "Documents"
	Compressed Category = "Compressed"
	Programs   Category = "Programs"
	Other      Category = "Other"
)

// All lists the categories in the order the UI should show them.
var All = []Category{Video, Music, Images, Documents, Compressed, Programs, Other}

var byExt = map[string]Category{}

func init() {
	add := func(c Category, exts string) {
		for _, e := range strings.Fields(exts) {
			byExt[e] = c
		}
	}
	add(Video, "mp4 mkv avi mov wmv flv webm m4v mpg mpeg 3gp ogv")
	add(Music, "mp3 m4a aac wav flac ogg oga opus wma aiff aif mid midi")
	add(Images, "jpg jpeg png gif webp bmp svg tif tiff heic avif ico")
	add(Documents, "pdf doc docx xls xlsx ppt pptx txt rtf odt ods odp csv epub mobi md")
	add(Compressed, "zip rar 7z tar gz tgz bz2 xz zst cab")
	add(Programs, "exe msi msix apk dmg pkg deb rpm appimage bat jar iso")
}

var byMIME = map[string]Category{
	"application/pdf":                               Documents,
	"text/plain":                                    Documents,
	"application/zip":                               Compressed,
	"application/x-zip-compressed":                  Compressed,
	"application/x-rar-compressed":                  Compressed,
	"application/vnd.rar":                           Compressed,
	"application/x-7z-compressed":                   Compressed,
	"application/gzip":                              Compressed,
	"application/x-gzip":                            Compressed,
	"application/x-tar":                             Compressed,
	"application/x-msdownload":                      Programs,
	"application/vnd.microsoft.portable-executable": Programs,
	"application/x-msi":                             Programs,
	"application/vnd.android.package-archive":       Programs,
}

// Classify looks at the file extension first (most reliable), then falls back
// to the Content-Type the server reported.
func Classify(fileName, contentType string) Category {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(fileName), "."))
	if c, ok := byExt[ext]; ok {
		return c
	}
	ct := strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	switch {
	case strings.HasPrefix(ct, "video/"):
		return Video
	case strings.HasPrefix(ct, "audio/"):
		return Music
	case strings.HasPrefix(ct, "image/"):
		return Images
	}
	if c, ok := byMIME[ct]; ok {
		return c
	}
	return Other
}

// Folder returns where a category's files are saved under base.
func Folder(base string, c Category) string {
	return filepath.Join(base, string(c))
}
