package nearby

import (
	"path"

	"github.com/schollz/croc/v11/src/croc"
)

// CrocFiles preserves the prepared file list, portable paths, and source
// metadata when the accepted transfer is dispatched through croc relay.
func (s Source) CrocFiles() ([]croc.FileInfo, []croc.FileInfo, error) {
	files := make([]croc.FileInfo, 0, s.Offer.Files)
	directories := make([]croc.FileInfo, 0, s.Offer.Folders)
	for _, item := range s.items {
		if item.Directory {
			directories = append(directories, croc.FileInfo{FolderRemote: item.Path})
			continue
		}
		file, err := item.open()
		if err != nil {
			return nil, nil, err
		}
		file.Close()
		files = append(files, croc.FileInfo{
			Name: path.Base(item.Path), FolderRemote: path.Dir(item.Path),
			LocalPath: item.local, Size: item.Size, Mode: item.info.Mode(), ModTime: item.info.ModTime(),
		})
	}
	return files, directories, nil
}
