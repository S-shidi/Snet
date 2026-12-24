//go:build !darwin

package client

import "errors"

func (d *Daemon) stageFileTransferPathsForSend(paths []string) ([]string, error) {
	return paths, nil
}

func (d *Daemon) prepareFileTransferDirViaDesktop(dir string) error {
	return errors.New("desktop file helper unavailable")
}

func (d *Daemon) saveReceivedFilesViaDesktop(saveDir string, names, tmpPaths []string) ([]string, error) {
	return nil, errors.New("desktop file helper unavailable")
}

func (d *Daemon) openFileTransferDirViaDesktop(dir string) (bool, error) {
	return false, nil
}

func (d *Daemon) fileTransferFreeBytesViaDesktop(dir string) (bool, int64, error) {
	return false, 0, nil
}
