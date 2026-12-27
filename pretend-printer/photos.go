package main

import (
	"crypto/tls"
	"encoding/binary"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var photoFiles string

// photos serves port 6000 the way the P1 and A series do. It never returns.
func photos(addr, code string, c *tls.Config) {
	names, _ := filepath.Glob(photoFiles)
	var list [][]byte
	for _, n := range names {
		b, err := os.ReadFile(n)
		if err != nil {
			log.Fatal(err)
		}
		list = append(list, b)
	}
	if len(list) == 0 {
		log.Fatal("no photos in ", photoFiles)
	}
	l, err := tls.Listen("tcp", addr+":6000", c)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("ready, %d photos", len(list))
	for {
		x, err := l.Accept()
		if err != nil {
			log.Fatal(err)
		}
		go func(x net.Conn) {
			defer x.Close()
			hello := make([]byte, 80)
			if _, err := io.ReadFull(x, hello); err != nil {
				return
			}
			name := func(b []byte) string { return strings.TrimRight(string(b), "\x00") }
			if binary.LittleEndian.Uint32(hello) != 0x40 || binary.LittleEndian.Uint32(hello[4:]) != 0x3000 || name(hello[16:48]) != "bblp" || name(hello[48:]) != code {
				log.Print("photos refused: login")
				return
			}
			log.Print("viewer watching")
			defer log.Print("viewer gone")
			for i := 0; ; i++ {
				time.Sleep(600 * time.Millisecond)
				if ctl("freeze") != nil {
					continue
				}
				b := list[i%len(list)]
				head := make([]byte, 16)
				binary.LittleEndian.PutUint32(head, uint32(len(b)))
				binary.LittleEndian.PutUint32(head[8:], 1)
				if _, err := x.Write(append(head, b...)); err != nil {
					return
				}
			}
		}(x)
	}
}
