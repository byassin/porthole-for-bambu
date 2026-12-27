package main

import (
	"bytes"
	_ "embed"
	"image"
	"image/png"
)

// The app's icon: a ship's porthole, and through it a print head laying a
// fresh layer. It's drawn in packaging/icon, small sizes fitted to their pixels.
//
//go:embed assets/emblem.png
var emblemPNG []byte

func emblem() image.Image {
	m, err := png.Decode(bytes.NewReader(emblemPNG))
	if err != nil {
		panic(err)
	}
	return m
}
