//go:build !linux

package receivefs

func (r *Root) publishNew(oldName, newName string) error {
	if err := r.root.Link(oldName, newName); err != nil {
		return err
	}
	return r.root.Remove(oldName)
}
