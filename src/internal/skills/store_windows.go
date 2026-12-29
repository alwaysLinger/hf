package skills

import (
	"os"
	"syscall"
)

// O_EXCL prevents following any existing file. The kernel also drops
// the lock on process exit, including when the process is terminated.
func lockStore(root *os.Root) (*os.File, error) {
	const deleteOnClose = 0x04000000
	return root.OpenFile(".hf-skills.lock", os.O_RDWR|os.O_CREATE|os.O_EXCL|deleteOnClose, 0600)
}

func singleLink(f *os.File, _ os.FileInfo) bool {
	var info syscall.ByHandleFileInformation
	return syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info) == nil && info.NumberOfLinks == 1 && info.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

// FlushFileBuffers works on files but not directory handles.
func syncStore(*os.Root) error { return nil }
