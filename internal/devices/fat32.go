package devices

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
)

// FAT32 support mirrors the host-directory backing used by the SD card model.
// Firmware performs its own filesystem parsing on the block device; this file
// builds and syncs FAT32 images when a host directory is used as backing.
type fat32Layout struct {
	sectorSize   int
	spc          int
	reserved     int
	numFATs      int
	totalSectors int
	fatSectors   int
	rootCluster  int
	dataOffset   int
}

func (l *fat32Layout) clusterSize() int  { return l.spc * l.sectorSize }
func (l *fat32Layout) fatOffset() int    { return l.reserved * l.sectorSize }
func (l *fat32Layout) dataSectors() int  { return l.totalSectors - l.reserved - l.numFATs*l.fatSectors }
func (l *fat32Layout) clusterCount() int { return l.dataSectors() / l.spc }
func (l *fat32Layout) clusterOffset(c int) int {
	return l.dataOffset + (c-2)*l.clusterSize()
}

func (l *fat32Layout) fatEntry(img []byte, cluster int) (int, error) {
	if cluster < 0 || cluster >= l.clusterCount()+2 {
		return 0, fmt.Errorf("fat32: cluster %d out of range", cluster)
	}
	off := l.fatOffset() + cluster*4
	if off+4 > len(img) {
		return 0, fmt.Errorf("fat32: FAT entry outside image")
	}
	v := int(binary.LittleEndian.Uint32(img[off:]) & 0x0FFFFFFF)
	return v, nil
}

func (l *fat32Layout) setFATEntry(img []byte, cluster, next int) {
	off := l.fatOffset() + cluster*4
	val := uint32(next) & 0x0FFFFFFF
	for f := 0; f < l.numFATs; f++ {
		o := off + f*l.fatSectors*l.sectorSize
		binary.LittleEndian.PutUint32(img[o:], val)
	}
}

func parseFAT32(img []byte) (*fat32Layout, error) {
	if len(img) < 512 {
		return nil, fmt.Errorf("fat32: image too small")
	}
	l := &fat32Layout{
		sectorSize: int(binary.LittleEndian.Uint16(img[11:])),
		spc:        int(img[13]),
		reserved:   int(binary.LittleEndian.Uint16(img[14:])),
		numFATs:    int(img[16]),
	}
	if l.sectorSize != fatSectorSize || l.spc == 0 || l.spc&(l.spc-1) != 0 ||
		l.reserved == 0 || l.numFATs == 0 {
		return nil, fmt.Errorf("fat32: unsupported boot sector")
	}
	rootEntries := int(binary.LittleEndian.Uint16(img[17:]))
	if rootEntries != 0 {
		return nil, fmt.Errorf("fat32: fixed root directory")
	}
	if binary.LittleEndian.Uint16(img[22:]) != 0 {
		return nil, fmt.Errorf("fat32: FAT16 size present")
	}
	total16 := int(binary.LittleEndian.Uint16(img[19:]))
	total32 := int(binary.LittleEndian.Uint32(img[32:]))
	if total16 != 0 {
		l.totalSectors = total16
	} else {
		l.totalSectors = total32
	}
	l.fatSectors = int(binary.LittleEndian.Uint32(img[36:]))
	l.rootCluster = int(binary.LittleEndian.Uint32(img[44:]))
	if l.totalSectors == 0 || l.fatSectors == 0 || l.rootCluster < 2 {
		return nil, fmt.Errorf("fat32: invalid geometry")
	}
	l.dataOffset = (l.reserved + l.numFATs*l.fatSectors) * l.sectorSize
	if l.dataOffset > len(img) || l.totalSectors*l.sectorSize > len(img) {
		return nil, fmt.Errorf("fat32: geometry exceeds image")
	}
	c := l.clusterCount()
	if c < 65525 || c > 0x0FFFFFF5 {
		return nil, fmt.Errorf("fat32: %d clusters is not FAT32", c)
	}
	if l.rootCluster >= c+2 {
		return nil, fmt.Errorf("fat32: root cluster %d out of range", l.rootCluster)
	}
	return l, nil
}

func buildFAT32Layout(totalSectors int) (*fat32Layout, error) {
	const (
		reserved = 32
		numFATs  = 2
		spc      = 1
	)
	fatSectors := 1
	for {
		data := totalSectors - reserved - numFATs*fatSectors
		if data <= 0 {
			return nil, fmt.Errorf("fat32: image too small")
		}
		clusters := data / spc
		need := ((clusters+2)*4 + fatSectorSize - 1) / fatSectorSize
		if need <= fatSectors {
			break
		}
		fatSectors = need
	}
	l := &fat32Layout{
		sectorSize:   fatSectorSize,
		spc:          spc,
		reserved:     reserved,
		numFATs:      numFATs,
		totalSectors: totalSectors,
		fatSectors:   fatSectors,
		rootCluster:  2,
	}
	l.dataOffset = (l.reserved + l.numFATs*l.fatSectors) * l.sectorSize
	if c := l.clusterCount(); c < 65525 || c > 0x0FFFFFF5 {
		return nil, fmt.Errorf("fat32: %d clusters is not FAT32", c)
	}
	if l.dataOffset >= totalSectors*l.sectorSize {
		return nil, fmt.Errorf("fat32: image too small")
	}
	return l, nil
}

// BuildFAT32FromDir packs a host directory into a FAT32 image and returns the
// image plus the relative paths present in it. The size must be large enough
// for at least 65525 clusters with 512-byte clusters (about 34 MiB).
func BuildFAT32FromDir(root string, size int) ([]byte, map[string]bool, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, nil, err
	}
	hostRoot, err := os.OpenRoot(abs)
	if err != nil {
		return nil, nil, fmt.Errorf("sd dir: %w", err)
	}
	defer func() { _ = hostRoot.Close() }()
	info, err := hostRoot.Stat(".")
	if err != nil {
		return nil, nil, fmt.Errorf("sd dir: %w", err)
	}
	if !info.IsDir() {
		return nil, nil, fmt.Errorf("sd dir: %s is not a directory", abs)
	}
	if size < 40<<20 {
		size = 40 << 20
	}
	size &^= fatSectorSize - 1
	l, err := buildFAT32Layout(size / fatSectorSize)
	if err != nil {
		return nil, nil, err
	}
	rootNode := &fatNode{name: "", root: true, dir: true}
	var hostBytes int64
	if err := scanHostDir(hostRoot, ".", rootNode, 0, &hostBytes); err != nil {
		return nil, nil, err
	}
	generateNames(rootNode)

	// Root directory is a normal cluster chain in FAT32. Count its entries
	// (including the volume label emitted by encodeDir) before allocating.
	rootBytes := dirBytes(rootNode) + 32
	rootGroups := (rootBytes + l.clusterSize() - 1) / l.clusterSize()
	rootGroups = max(1, rootGroups)
	next := 2
	rootNode.clusters, next = allocChain(next, rootGroups)
	if err := allocate32Children(rootNode, l, &next); err != nil {
		return nil, nil, err
	}
	if next > l.clusterCount()+2 {
		return nil, nil, fmt.Errorf("sd dir: directory does not fit in the image")
	}

	img := make([]byte, l.totalSectors*l.sectorSize)
	writeFAT32BootSector(img, l)
	// FSInfo sector 1 and backup boot sector 6 give common hosts/fsck the
	// expected layout. Clusters 2..next-1 are allocated.
	usedClusters := next - 2
	freeClusters := uint32(l.clusterCount() - usedClusters)
	binary.LittleEndian.PutUint32(img[fatSectorSize+0:], 0x41615252)
	binary.LittleEndian.PutUint32(img[fatSectorSize+484:], 0x61417272)
	binary.LittleEndian.PutUint32(img[fatSectorSize+488:], freeClusters)
	binary.LittleEndian.PutUint32(img[fatSectorSize+492:], uint32(next))
	binary.LittleEndian.PutUint32(img[fatSectorSize+508:], 0xAA550000)
	copy(img[6*fatSectorSize:7*fatSectorSize], img[0:fatSectorSize])

	l.setFATEntry(img, 0, 0x0FFFFFF8)
	l.setFATEntry(img, 1, 0x0FFFFFFF)
	for _, n := range allNodes(rootNode) {
		for i, c := range n.clusters {
			end := 0x0FFFFFFF
			if i+1 < len(n.clusters) {
				end = n.clusters[i+1]
			}
			l.setFATEntry(img, c, end)
		}
	}
	rootBuf, err := encodeDir(rootNode, 0, true)
	if err != nil {
		return nil, nil, err
	}
	if len(rootBuf) > len(rootNode.clusters)*l.clusterSize() {
		return nil, nil, fmt.Errorf("sd dir: root directory outgrew its clusters")
	}
	writeClusters32(img, l, rootNode.clusters, rootBuf)
	for _, n := range allNodes(rootNode) {
		if n == rootNode {
			continue
		}
		if n.dir {
			buf, err := encodeDir(n, n.parentCluster, false)
			if err != nil {
				return nil, nil, err
			}
			if len(buf) > len(n.clusters)*l.clusterSize() {
				return nil, nil, fmt.Errorf("sd dir: directory %s outgrew its clusters", n.name)
			}
			writeClusters32(img, l, n.clusters, buf)
			continue
		}
		writeClusters32(img, l, n.clusters, n.data)
	}
	manifest := map[string]bool{}
	collectManifest(rootNode, "", manifest)
	return img, manifest, nil
}

func allocate32Children(node *fatNode, l *fat32Layout, next *int) error {
	for _, child := range node.children {
		if !node.root && len(node.clusters) > 0 {
			child.parentCluster = node.clusters[0]
		}
		if child.dir {
			bytes := dirBytes(child)
			groups := (bytes + l.clusterSize() - 1) / l.clusterSize()
			if groups == 0 {
				groups = 1
			}
			child.clusters, *next = allocChain(*next, groups)
			if err := allocate32Children(child, l, next); err != nil {
				return err
			}
		} else {
			groups := (len(child.data) + l.clusterSize() - 1) / l.clusterSize()
			child.clusters, *next = allocChain(*next, groups)
		}
	}
	return nil
}

func writeClusters32(img []byte, l *fat32Layout, clusters []int, data []byte) {
	off := 0
	for _, c := range clusters {
		n := min(l.clusterSize(), len(data)-off)
		if n <= 0 {
			break
		}
		copy(img[l.clusterOffset(c):], data[off:off+n])
		off += n
	}
}

func writeFAT32BootSector(img []byte, l *fat32Layout) {
	bs := img[:l.sectorSize]
	bs[0], bs[1], bs[2] = 0xEB, 0x58, 0x90
	copy(bs[3:11], "RP2350SI")
	binary.LittleEndian.PutUint16(bs[11:], uint16(l.sectorSize))
	bs[13] = byte(l.spc)
	binary.LittleEndian.PutUint16(bs[14:], uint16(l.reserved))
	bs[16] = byte(l.numFATs)
	binary.LittleEndian.PutUint16(bs[17:], 0) // root entries
	binary.LittleEndian.PutUint16(bs[19:], 0) // total16
	bs[21] = 0xF8
	binary.LittleEndian.PutUint16(bs[22:], 0) // FATSz16
	binary.LittleEndian.PutUint16(bs[24:], 63)
	binary.LittleEndian.PutUint16(bs[26:], 255)
	binary.LittleEndian.PutUint32(bs[32:], uint32(l.totalSectors))
	binary.LittleEndian.PutUint32(bs[36:], uint32(l.fatSectors))
	binary.LittleEndian.PutUint16(bs[40:], 0) // ext flags
	binary.LittleEndian.PutUint16(bs[42:], 0) // FS version
	binary.LittleEndian.PutUint32(bs[44:], uint32(l.rootCluster))
	binary.LittleEndian.PutUint16(bs[48:], 1) // FSInfo
	binary.LittleEndian.PutUint16(bs[50:], 6) // backup boot sector
	bs[64] = 0x80
	bs[66] = 0x29
	binary.LittleEndian.PutUint32(bs[67:], 0x2350_0032)
	copy(bs[71:82], "RP2350SIM  ")
	copy(bs[82:90], "FAT32   ")
	bs[510], bs[511] = 0x55, 0xAA
}

func chainBytes32(img []byte, l *fat32Layout, start int) ([]byte, error) {
	return readClusterChain32(img, l, start, -1)
}

func readClusterChain32(img []byte, l *fat32Layout, start, size int) ([]byte, error) {
	if start < 2 || start >= l.clusterCount()+2 {
		return nil, fmt.Errorf("fat32: invalid cluster %d", start)
	}
	maxClusters := l.clusterCount()
	var out []byte
	seen := 0
	cur := start
	for {
		if cur < 2 || cur >= l.clusterCount()+2 || seen > maxClusters {
			return nil, fmt.Errorf("fat32: bad cluster chain at %d", cur)
		}
		off := l.clusterOffset(cur)
		cs := l.clusterSize()
		if off < 0 || off+cs > len(img) {
			return nil, fmt.Errorf("fat32: cluster %d outside image", cur)
		}
		need := cs
		if size >= 0 {
			need = min(cs, size-len(out))
			if need <= 0 {
				break
			}
		}
		out = append(out, img[off:off+need]...)
		if size >= 0 && len(out) >= size {
			break
		}
		next, err := l.fatEntry(img, cur)
		if err != nil {
			return nil, err
		}
		if next >= 0x0FFFFFF8 {
			break
		}
		if next == 0x0FFFFFF7 {
			return nil, fmt.Errorf("fat32: bad cluster in chain")
		}
		cur = next
		seen++
	}
	return out, nil
}

func readDirEntries32(img []byte, l *fat32Layout, cluster int) ([]fatDirEntry, error) {
	data, err := chainBytes32(img, l, cluster)
	if err != nil {
		return nil, err
	}
	var out []fatDirEntry
	var lfn []uint16
	for off := 0; off+32 <= len(data); off += 32 {
		e := data[off : off+32]
		if e[0] == 0x00 {
			break
		}
		if e[0] == 0xE5 {
			lfn = nil
			continue
		}
		attr := e[11]
		if attr&0x3F == 0x0F {
			ord := e[0]
			if ord&0x40 != 0 {
				n := int(ord & 0x1F)
				if n == 0 || n > 20 {
					continue
				}
				lfn = make([]uint16, n*13)
			}
			if lfn == nil {
				continue
			}
			seq := int(ord & 0x1F)
			if seq < 1 || seq > len(lfn)/13 {
				continue
			}
			base := (seq - 1) * 13
			offsets := [...]int{1, 3, 5, 7, 9, 14, 16, 18, 20, 22, 24, 28, 30}
			for j, off := range offsets {
				lfn[base+j] = binary.LittleEndian.Uint16(e[off:])
			}
			continue
		}
		if attr&0x08 != 0 { // volume label
			lfn = nil
			continue
		}
		short := [11]byte{}
		copy(short[:], e[:11])
		name := displayShort(short)
		if lfn != nil {
			if l := decodeLFN(lfn); l != "" {
				name = l
			}
		}
		lfn = nil
		if name == "." || name == ".." || name == "" {
			continue
		}
		cluster := int(binary.LittleEndian.Uint16(e[26:])) | int(binary.LittleEndian.Uint16(e[20:]))<<16
		out = append(out, fatDirEntry{
			name:    name,
			attr:    attr,
			cluster: cluster,
			size:    int(binary.LittleEndian.Uint32(e[28:])),
			mtime:   fatTime(binary.LittleEndian.Uint16(e[24:]), binary.LittleEndian.Uint16(e[22:])),
		})
	}
	return out, nil
}
