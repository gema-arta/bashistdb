// Copyright (c) 2015-2026, Marios Andreopoulos.
//
// This file is part of bashistdb.
//
//      Bashistdb is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
//      Bashistdb is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.
//
//      You should have received a copy of the GNU General Public License
// along with bashistdb.  If not, see <http://www.gnu.org/licenses/>.

package netfs

import "syscall"

// Remote tells whether the file is on a network file system. The numbers are
// those of statfs(2) and /usr/include/linux/magic.h.
func Remote(path string) bool {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(path, &fs); err != nil {
		return false
	}
	switch uint32(fs.Type) {
	case 0x6969, // NFS
		0x517B, 0xFF534D42, 0xFE534D42, // SMB, also known as CIFS
		0x01021997,             // 9P: folders of the host in a virtual machine, Windows drives in WSL
		0x65735546,             // FUSE: sshfs and others. Some are local, but there is no telling.
		0x786F4256, 0xBACBACBC, // Shared folders of VirtualBox and VMware
		0x5346414F, 0x6B414653, // AFS
		0x00C36400, // Ceph
		0x0BD00BD0, // Lustre
		0x47504653, // GPFS
		0x19830326, // BeeGFS
		0x01161970, // GFS2
		0x7461636F, // OCFS2
		0x73757245, // Coda
		0x564C:     // NCP
		return true
	}
	return false
}
