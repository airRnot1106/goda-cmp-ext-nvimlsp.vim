package main

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"sort"
)

// The msgpack that Neovim's RPC needs. It is written here so that the driver
// shares no code with the dependencies it verifies.

func encode(b []byte, v any) []byte {
	u32 := func(tag byte, n int) { b = binary.BigEndian.AppendUint32(append(b, tag), uint32(n)) }
	switch x := v.(type) {
	case nil:
		return append(b, 0xc0)
	case bool:
		if x {
			return append(b, 0xc3)
		}
		return append(b, 0xc2)
	case int:
		return binary.BigEndian.AppendUint64(append(b, 0xd3), uint64(x))
	case string:
		u32(0xdb, len(x))
		return append(b, x...)
	case []any:
		u32(0xdd, len(x))
		for _, e := range x {
			b = encode(b, e)
		}
		return b
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		u32(0xdf, len(x))
		for _, k := range keys {
			b = encode(encode(b, k), x[k])
		}
		return b
	}
	panic(fmt.Sprintf("msgpack: %T", v))
}

func decode(r *bufio.Reader) (any, error) {
	t, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	uintN := func(n int) (uint64, error) {
		var buf [8]byte
		_, err := io.ReadFull(r, buf[8-n:])
		return binary.BigEndian.Uint64(buf[:]), err
	}
	str := func(n uint64, err error) (any, error) {
		if err != nil {
			return nil, err
		}
		buf := make([]byte, n)
		_, err = io.ReadFull(r, buf)
		return string(buf), err
	}
	arr := func(n uint64, err error) (any, error) {
		if err != nil {
			return nil, err
		}
		out := make([]any, n)
		for i := range out {
			if out[i], err = decode(r); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	dict := func(n uint64, err error) (any, error) {
		if err != nil {
			return nil, err
		}
		out := make(map[string]any, n)
		for range n {
			k, err := decode(r)
			if err != nil {
				return nil, err
			}
			if out[fmt.Sprint(k)], err = decode(r); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	ext := func(n uint64, err error) (any, error) {
		if err == nil {
			_, err = r.ReadByte()
		}
		return str(n, err)
	}
	switch {
	case t < 0x80:
		return int64(t), nil
	case t < 0x90:
		return dict(uint64(t&0xf), nil)
	case t < 0xa0:
		return arr(uint64(t&0xf), nil)
	case t < 0xc0:
		return str(uint64(t&0x1f), nil)
	case t >= 0xe0:
		return int64(int8(t)), nil
	}
	switch t {
	case 0xc0:
		return nil, nil
	case 0xc2:
		return false, nil
	case 0xc3:
		return true, nil
	case 0xc4, 0xd9:
		return str(uintN(1))
	case 0xc5, 0xda:
		return str(uintN(2))
	case 0xc6, 0xdb:
		return str(uintN(4))
	case 0xc7, 0xc8, 0xc9:
		return ext(uintN(1 << (t - 0xc7)))
	case 0xca:
		n, err := uintN(4)
		return float64(math.Float32frombits(uint32(n))), err
	case 0xcb:
		n, err := uintN(8)
		return math.Float64frombits(n), err
	case 0xcc, 0xcd, 0xce, 0xcf:
		n, err := uintN(1 << (t - 0xcc))
		return int64(n), err
	case 0xd0:
		n, err := uintN(1)
		return int64(int8(n)), err
	case 0xd1:
		n, err := uintN(2)
		return int64(int16(n)), err
	case 0xd2:
		n, err := uintN(4)
		return int64(int32(n)), err
	case 0xd3:
		n, err := uintN(8)
		return int64(n), err
	case 0xd4, 0xd5, 0xd6, 0xd7, 0xd8:
		return ext(uint64(1)<<(t-0xd4), nil)
	case 0xdc:
		return arr(uintN(2))
	case 0xdd:
		return arr(uintN(4))
	case 0xde:
		return dict(uintN(2))
	case 0xdf:
		return dict(uintN(4))
	}
	return nil, fmt.Errorf("msgpack: byte %#x", t)
}
