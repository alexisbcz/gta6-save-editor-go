package savecore

import (
	"errors"
	"fmt"
)

// LZ4Decompress decodes an LZ4 block of the given decoded size.
func LZ4Decompress(src []byte, size int) ([]byte, error) {
	out := make([]byte, size)
	i, o := 0, 0
	for i < len(src) {
		t := src[i]
		i++
		n := int(t >> 4)
		if n == 15 {
			for {
				if i >= len(src) {
					return nil, errors.New("LZ4: truncated length")
				}
				x := src[i]
				i++
				n += int(x)
				if x != 255 {
					break
				}
			}
		}
		if i+n > len(src) || o+n > size {
			return nil, errors.New("LZ4: literal run out of range")
		}
		copy(out[o:], src[i:i+n])
		i += n
		o += n
		if i >= len(src) {
			break
		}
		if i+2 > len(src) {
			return nil, errors.New("LZ4: truncated match")
		}
		off := int(src[i]) | int(src[i+1])<<8
		i += 2
		m := int(t&15) + 4
		if t&15 == 15 {
			for {
				if i >= len(src) {
					return nil, errors.New("LZ4: truncated length")
				}
				x := src[i]
				i++
				m += int(x)
				if x != 255 {
					break
				}
			}
		}
		if off == 0 || off > o {
			return nil, errors.New("LZ4: bad match offset")
		}
		if o+m > size {
			return nil, fmt.Errorf("LZ4: more than the %d bytes the header says", size)
		}
		for k := 0; k < m; k++ {
			out[o] = out[o-off]
			o++
		}
	}
	if o != size {
		return nil, fmt.Errorf("LZ4: %d bytes, the header says %d", o, size)
	}
	return out, nil
}

// LZ4Compress is the upstream editor's greedy LZ4 block compressor (the same bytes for the same input).
func LZ4Compress(src []byte) []byte {
	n := len(src)
	out := make([]byte, n+(n+254)/255+16)
	o := 0
	tab := make([]int32, 1<<16)
	for i := range tab {
		tab[i] = -1
	}
	r32 := func(i int) uint32 {
		return uint32(src[i]) | uint32(src[i+1])<<8 | uint32(src[i+2])<<16 | uint32(src[i+3])<<24
	}
	length := func(v int) {
		for v >= 255 {
			out[o] = 255
			o++
			v -= 255
		}
		out[o] = byte(v)
		o++
	}
	emit := func(a, b, off, ml int, last bool) {
		lit := b - a
		tok := o
		o++
		mm := 0
		if !last {
			mm = min(ml-4, 15)
		}
		out[tok] = byte(min(lit, 15)<<4 | mm)
		if lit >= 15 {
			length(lit - 15)
		}
		copy(out[o:], src[a:b])
		o += lit
		if last {
			return
		}
		out[o] = byte(off)
		out[o+1] = byte(off >> 8)
		o += 2
		if ml-4 >= 15 {
			length(ml - 4 - 15)
		}
	}
	anchor, i := 0, 0
	mflimit, mlimit := n-12, n-5
	for i < mflimit {
		v := r32(i)
		h := (v * 2654435761) >> 16
		ref := int(tab[h])
		tab[h] = int32(i)
		if ref >= 0 && i-ref < 65536 && r32(ref) == v {
			m := 4
			for i+m < mlimit && src[ref+m] == src[i+m] {
				m++
			}
			emit(anchor, i, i-ref, m, false)
			i += m
			anchor = i
		} else {
			i++
		}
	}
	emit(anchor, n, 0, 0, true)
	return out[:o]
}
