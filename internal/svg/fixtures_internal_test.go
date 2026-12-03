package svg

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
)

// checkerPNG is a 4x4 image: red, green, blue and semi-transparent black
// quadrants, 2x2 pixels each.
func checkerPNG() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			c := color.NRGBA{255, 0, 0, 255}
			switch {
			case x >= 2 && y < 2:
				c = color.NRGBA{0, 160, 0, 255}
			case x < 2 && y >= 2:
				c = color.NRGBA{0, 0, 255, 255}
			case x >= 2 && y >= 2:
				c = color.NRGBA{0, 0, 0, 96}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

var checkerURI = "data:image/png;base64," + base64.StdEncoding.EncodeToString(checkerPNG())

const gearPath = `M19.14 12.94c.04-.3.06-.61.06-.94 0-.32-.02-.64-.07-.94l2.03-1.58c.18-.14.23-.41.12-.61l-1.92-3.32c-.12-.22-.37-.29-.59-.22l-2.39.96c-.5-.38-1.03-.7-1.62-.94l-.36-2.54c-.04-.24-.24-.41-.48-.41h-3.84c-.24 0-.43.17-.47.41l-.36 2.54c-.59.24-1.13.57-1.62.94l-2.39-.96c-.22-.08-.47 0-.59.22L2.74 8.87c-.12.21-.08.47.12.61l2.03 1.58c-.05.3-.09.63-.09.94s.02.64.07.94l-2.03 1.58c-.18.14-.23.41-.12.61l1.92 3.32c.12.22.37.29.59.22l2.39-.96c.5.38 1.03.7 1.62.94l.36 2.54c.05.24.24.41.48.41h3.84c.24 0 .44-.17.47-.41l.36-2.54c.59-.24 1.13-.56 1.62-.94l2.39.96c.22.08.47 0 .59-.22l1.92-3.32c.12-.22.07-.47-.12-.61l-2.01-1.58zM12 15.6c-1.98 0-3.6-1.62-3.6-3.6s1.62-3.6 3.6-3.6 3.6 1.62 3.6 3.6-1.62 3.6-3.6 3.6z`

// fixtures are the SVG documents used by the visual, structural and
// robustness tests. Names are lower-case with the HTML parser in mind, but
// the sources use the proper mixed-case SVG spelling.
var fixtures = map[string]string{
	"shapes": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 240 160">
  <rect x="10" y="10" width="60" height="40" fill="#e74c3c"/>
  <rect x="85" y="10" width="60" height="40" rx="12" fill="rgb(52,152,219)" stroke="navy" stroke-width="3"/>
  <rect x="160" y="10" width="60" height="40" rx="30" ry="8" fill="none" stroke="hsl(120,60%,35%)" stroke-width="4" stroke-dasharray="8 4"/>
  <circle cx="40" cy="85" r="22" fill="gold" stroke="#000" stroke-width="2"/>
  <ellipse cx="115" cy="85" rx="32" ry="16" fill="rgba(128,0,128,.5)" stroke="purple"/>
  <line x1="165" y1="70" x2="225" y2="70" stroke="black" stroke-width="8" stroke-linecap="butt"/>
  <line x1="165" y1="85" x2="225" y2="85" stroke="black" stroke-width="8" stroke-linecap="round"/>
  <line x1="165" y1="100" x2="225" y2="100" stroke="black" stroke-width="8" stroke-linecap="square"/>
  <line x1="165" y1="60" x2="165" y2="110" stroke="red" stroke-width=".5"/>
  <line x1="225" y1="60" x2="225" y2="110" stroke="red" stroke-width=".5"/>
  <polyline points="10,150 30,120 50,150" fill="none" stroke="#333" stroke-width="6" stroke-linejoin="miter"/>
  <polyline points="65,150 85,120 105,150" fill="none" stroke="#333" stroke-width="6" stroke-linejoin="round"/>
  <polyline points="120,150 140,120 160,150" fill="none" stroke="#333" stroke-width="6" stroke-linejoin="bevel"/>
  <polygon points="200,115 207,135 228,135 211,147 218,155 200,150 182,155 189,147 172,135 193,135" fill="orange" stroke="brown" stroke-dasharray="3,2" stroke-dashoffset="1"/>
</svg>`,

	"icons": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 80">
  <g transform="translate(4 4) scale(1.4)">
    <path d="` + gearPath + `" fill="#455a64"/>
  </g>
  <g transform="translate(44 4) scale(1.4)">
    <path fill="#c62828" d="M12 21.35l-1.45-1.32C5.4 15.36 2 12.28 2 8.5 2 5.42 4.42 3 7.5 3c1.74 0 3.41.81 4.5 2.09C13.09 3.81 14.76 3 16.5 3 19.58 3 22 5.42 22 8.5c0 3.78-3.4 6.86-8.55 11.54L12 21.35z"/>
  </g>
  <g transform="translate(82 4) scale(1.4)">
    <path fill="#1565c0" d="M12 2C6.48 2 2 6.48 2 12s4.48 10 10 10 10-4.48 10-10S17.52 2 12 2zm1 15h-2v-6h2v6zm0-8h-2V7h2v2z"/>
  </g>
  <path transform="translate(4 42)" fill="teal" fill-rule="evenodd" d="M16 2 25.4 30.9.8 13h30.4L6.6 30.9z"/>
  <path transform="translate(44 42)" fill="teal" fill-rule="nonzero" d="M16 2 25.4 30.9.8 13h30.4L6.6 30.9z"/>
  <path transform="translate(82 42)" fill="#6a1b9a" fill-rule="evenodd" d="M2 16a14 14 0 1028 0a14 14 0 10-28 0zM8 16a8 8 0 0116 0 8 8 0 01-16 0zm5-3h6v6h-6z"/>
</svg>`,

	"paths": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 200 120" fill="none" stroke="#222" stroke-width="2">
  <path d="M10 30 Q 30 0 50 30 T 90 30 T 130 30" stroke="crimson"/>
  <path d="M10,60 C 20,40 40,40 50,60 S 80,80 90,60 s 30 -20 40 0" stroke="royalblue"/>
  <path d="M150 20 h30 v20 h-30 z m10 5 v10 h10 v-10 z" fill="#8bc34a" fill-rule="evenodd"/>
  <path d="M10 100 A 20 10 0 0 1 50 100 A 20 10 0 0 0 90 100 a 20 20 30 1 1 30 0" stroke="darkgreen"/>
  <path d="M150 70 l15 30 l-30 0 Z L 185 70" stroke="orange" stroke-linejoin="round"/>
  <path d="m140 110.5.5-10 10 0-5.5 10e0z" fill="#ffc107" stroke-width=".5"/>
</svg>`,

	"transforms": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 200 120">
  <g transform="translate(50,60)">
    <g fill="none" stroke="#bbb"><line x1="-45" x2="45"/><line y1="-45" y2="45"/></g>
    <g transform="rotate(30)">
      <rect x="-30" y="-10" width="60" height="20" fill="#2196f3" fill-opacity=".8"/>
      <g transform="scale(.5) translate(60 0) rotate(45)">
        <rect x="-20" y="-20" width="40" height="40" fill="#ff5722"/>
      </g>
    </g>
  </g>
  <rect x="0" y="0" width="30" height="30" fill="#4caf50" transform="translate(120 15) skewX(30)"/>
  <rect x="0" y="0" width="30" height="30" fill="#9c27b0" transform="matrix(1 .5 0 1 120 60)"/>
  <rect x="-10" y="-10" width="20" height="20" fill="none" stroke="#000" stroke-width="4" transform="translate(175 30) scale(1 2.5) rotate(45)"/>
  <rect x="165" y="80" width="20" height="20" fill="#795548" transform="rotate(45 175 90)"/>
</svg>`,

	"gradients": `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 300 200">
  <defs>
    <linearGradient id="lin">
      <stop offset="0" stop-color="#f00"/>
      <stop offset="0.5" stop-color="#ff0"/>
      <stop offset="1" stop-color="#00f"/>
    </linearGradient>
    <linearGradient id="diag" xlink:href="#lin" x1="0" y1="0" x2="1" y2="1"/>
    <linearGradient id="user" gradientUnits="userSpaceOnUse" x1="110" y1="0" x2="190" y2="0">
      <stop offset="0%" style="stop-color:#000"/>
      <stop offset="50%" style="stop-color:#000"/>
      <stop offset="50%" style="stop-color:#0c0"/>
      <stop offset="100%" style="stop-color:#fff"/>
    </linearGradient>
    <linearGradient id="rot" href="#lin" gradientTransform="rotate(90 .5 .5)"/>
    <radialGradient id="rad">
      <stop offset="0" stop-color="white"/>
      <stop offset="1" stop-color="#d32f2f"/>
    </radialGradient>
    <radialGradient id="focal" cx=".5" cy=".5" r=".5" fx=".25" fy=".25" href="#rad"/>
    <radialGradient id="raduser" gradientUnits="userSpaceOnUse" cx="250" cy="150" r="40">
      <stop offset="0" stop-color="#ffeb3b"/>
      <stop offset=".6" stop-color="#ff9800"/>
      <stop offset="1" stop-color="#3f51b5"/>
    </radialGradient>
    <linearGradient id="fade" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0" stop-color="#1a237e"/>
      <stop offset="1" stop-color="#1a237e" stop-opacity="0"/>
    </linearGradient>
  </defs>
  <rect x="10" y="10" width="80" height="50" fill="url(#lin)"/>
  <rect x="110" y="10" width="80" height="50" fill="url(#user)"/>
  <rect x="210" y="10" width="80" height="50" fill="url(#diag)" stroke="#000"/>
  <rect x="10" y="75" width="80" height="50" fill="url(#rot)"/>
  <ellipse cx="150" cy="100" rx="40" ry="25" fill="url(#rad)"/>
  <circle cx="250" cy="100" r="25" fill="url(#focal)"/>
  <rect x="10" y="140" width="80" height="50" fill="none" stroke="url(#lin)" stroke-width="10"/>
  <g stroke="#999" stroke-width="4"><line x1="110" y1="150" x2="190" y2="180"/><line x1="110" y1="180" x2="190" y2="150"/></g>
  <rect x="110" y="140" width="80" height="50" fill="url(#fade)"/>
  <rect x="210" y="140" width="80" height="50" fill="url(#raduser)"/>
  <rect x="280" y="180" width="15" height="15" fill="url(#missing) lime"/>
  <rect x="280" y="160" width="15" height="15" fill="url(#missing)" stroke="#000"/>
</svg>`,

	"clip": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 240 100">
  <defs>
    <clipPath id="circle"><circle cx="50" cy="50" r="40"/></clipPath>
    <clipPath id="obb" clipPathUnits="objectBoundingBox"><path d="M.5 0 1 .5 .5 1 0 .5z"/></clipPath>
    <clipPath id="two">
      <rect x="170" y="10" width="40" height="40"/>
      <circle cx="205" cy="60" r="28" transform="scale(1 1)"/>
      <path d="M165 60h20v30h-20z" clip-rule="evenodd"/>
    </clipPath>
    <pattern id="p" width="4" height="4" patternUnits="userSpaceOnUse"><rect width="2" height="2"/></pattern>
  </defs>
  <g clip-path="url(#circle)">
    <rect width="100" height="100" fill="#ffe082"/>
    <g stroke="#e65100" stroke-width="6"><path d="M0 10h100M0 30h100M0 50h100M0 70h100M0 90h100"/></g>
  </g>
  <rect x="100" y="20" width="60" height="60" fill="#00897b" clip-path="url(#obb)"/>
  <rect x="100" y="20" width="60" height="60" fill="none" stroke="#bbb"/>
  <g clip-path="url(#two)"><rect x="160" width="80" height="100" fill="#5c6bc0"/></g>
  <rect x="2" y="2" width="10" height="10" fill="url(#p) #c00"/>
</svg>`,

	"text": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 300 160" font-family="Helvetica, Arial, sans-serif">
  <line x1="150" y1="5" x2="150" y2="75" stroke="#f44336" stroke-width=".5"/>
  <text x="150" y="20" font-size="14">start anchored</text>
  <text x="150" y="40" font-size="14" text-anchor="middle">middle anchored</text>
  <text x="150" y="60" font-size="14" text-anchor="end">end anchored</text>
  <text x="10" y="90" font-size="12">
    plain <tspan font-weight="bold">bold</tspan> <tspan font-style="italic" fill="#1565c0">italic blue</tspan>
    <tspan x="10" dy="16">second line via tspan</tspan>
    <tspan dx="10" dy="-4" font-size="8">raised</tspan>
  </text>
  <text x="200" y="100" font-size="20" font-family="Times, serif" fill="none" stroke="#2e7d32" stroke-width=".7">Outline</text>
  <text transform="translate(280 150) rotate(-90)" font-size="10" fill="#6a1b9a">rotated label</text>
  <line x1="10" y1="140" x2="190" y2="140" stroke="#f44336" stroke-width=".5"/>
  <text y="140" font-size="11"><tspan x="10">base</tspan><tspan x="50" dominant-baseline="middle">middle</tspan><tspan x="100" dominant-baseline="hanging">hanging</tspan><tspan x="150" letter-spacing="2">spaced</tspan></text>
</svg>`,

	"use": `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 240 100">
  <use href="#later" x="5" y="5"/>
  <defs>
    <g id="later"><rect width="30" height="30" rx="4"/><circle cx="15" cy="15" r="8" fill="white"/></g>
    <symbol id="home" viewBox="0 0 24 24"><path d="M10 20v-6h4v6h5v-8h3L12 3 2 12h3v8z"/></symbol>
    <symbol id="ring" viewBox="0 0 10 10" preserveAspectRatio="none"><circle cx="5" cy="5" r="4" fill="none" stroke="currentColor" stroke-width="1.5"/></symbol>
    <path id="tri" d="M0 0h20l-10 17z"/>
  </defs>
  <use xlink:href="#later" x="45" y="5" fill="#e91e63"/>
  <use href="#later" transform="translate(85 5) scale(.5)" fill="#3f51b5" opacity=".5"/>
  <use href="#home" x="5" y="45" width="48" height="48" fill="#00695c"/>
  <use href="#home" x="60" y="45" width="24" height="48" fill="#ef6c00"/>
  <rect x="60" y="45" width="24" height="48" fill="none" stroke="#ccc" stroke-width=".5"/>
  <use href="#ring" x="95" y="45" width="60" height="30" color="#ad1457"/>
  <g fill="#558b2f" stroke="#1b5e20"><use href="#tri" x="170" y="10"/><use href="#tri" x="195" y="10" fill="none"/></g>
  <use href="#self" id="self"/>
  <g id="loop"><use href="#loop"/></g>
  <use href="#nowhere"/>
  <svg x="165" y="45" width="60" height="45" viewBox="0 0 20 20" preserveAspectRatio="xMaxYMax meet">
    <rect width="20" height="20" fill="#bbdefb"/>
    <circle cx="10" cy="10" r="12" fill="#1976d2"/>
    <rect width="50%" height="50%" fill="#0d47a1"/>
  </svg>
</svg>`,

	"aspect": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40">
  <rect x="-100" y="-100" width="240" height="240" fill="#fff3e0"/>
  <rect width="40" height="40" fill="#ffcc80"/>
  <circle cx="20" cy="20" r="20" fill="#ef6c00"/>
  <path d="M4 20 20 4v10h16v12H20v10z" fill="white"/>
</svg>`,

	"image": `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 200 100">
  <rect width="200" height="100" fill="#eee"/>
  <image x="10" y="10" width="40" height="40" href="` + checkerURI + `"/>
  <rect x="60" y="10" width="60" height="30" fill="none" stroke="#999"/>
  <image x="60" y="10" width="60" height="30" xlink:href="` + checkerURI + `"/>
  <rect x="130" y="10" width="60" height="30" fill="none" stroke="#999"/>
  <image x="130" y="10" width="60" height="30" preserveAspectRatio="none" href="` + checkerURI + `" opacity=".5"/>
  <rect x="60" y="55" width="60" height="30" fill="none" stroke="#999"/>
  <image x="60" y="55" width="60" height="30" preserveAspectRatio="xMidYMid slice" href="` + checkerURI + `"/>
  <image x="10" y="60" width="30" href="` + checkerURI + `" transform="rotate(10 25 75)"/>
  <image x="130" y="55" width="60" height="30" href="data:image/svg+xml;utf8,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 10 10'%3E%3Ccircle cx='5' cy='5' r='5' fill='%23009688'/%3E%3C/svg%3E"/>
  <image x="0" y="0" width="10" height="10" href="data:image/png;base64,AAAA"/>
</svg>`,

	"chart": `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd" [
  <!ENTITY accent "#d81b60">
]>
<!-- a small bar chart -->
<svg xmlns="http://www.w3.org/2000/svg" width="320" height="200" viewBox="0 0 320 200">
  <style type="text/css"><![CDATA[
    .axis { stroke: #333; stroke-width: 1; fill: none }
    .grid { stroke: #ccc; stroke-dasharray: 2 2 }
    .bar { fill: steelblue }
    .bar.hot { fill: &accent; }
    #trend { fill: none; stroke: #2e7d32; stroke-width: 2; stroke-linejoin: round }
    text { font-family: Helvetica, sans-serif; font-size: 10px; fill: #333 }
    text.title { font-size: 14px; font-weight: bold; text-anchor: middle }
    .dot { fill: white; stroke: #2e7d32; stroke-width: 1.5 }
  ]]></style>
  <title>Quarterly results</title>
  <desc>Not rendered</desc>
  <text class="title" x="170" y="18">Quarterly results</text>
  <g class="grid">
    <line x1="40" y1="130" x2="300" y2="130"/><line x1="40" y1="90" x2="300" y2="90"/><line x1="40" y1="50" x2="300" y2="50"/>
  </g>
  <rect class="bar" x="60" y="110" width="40" height="60"/>
  <rect class="bar" x="120" y="80" width="40" height="90"/>
  <rect class="bar hot" x="180" y="40" width="40" height="130"/>
  <rect class="bar" x="240" y="95" width="40" height="75" style="fill: #90caf9"/>
  <polyline id="trend" points="80,120 140,95 200,60 260,100"/>
  <circle class="dot" cx="80" cy="120" r="3"/><circle class="dot" cx="140" cy="95" r="3"/>
  <circle class="dot" cx="200" cy="60" r="3"/><circle class="dot" cx="260" cy="100" r="3"/>
  <path class="axis" d="M40 30V170H300"/>
  <g text-anchor="end"><text x="36" y="173">0</text><text x="36" y="133">50</text><text x="36" y="93">100</text><text x="36" y="53">150</text></g>
  <g text-anchor="middle"><text x="80" y="184">Q1</text><text x="140" y="184">Q2</text><text x="200" y="184">Q3</text><text x="260" y="184">Q4</text></g>
</svg>`,
}

// fixtureNames lists the fixtures in a stable order.
var fixtureNames = []string{"shapes", "icons", "paths", "transforms", "gradients", "clip", "text", "use", "aspect", "image", "chart"}

func init() {
	for _, n := range fixtureNames {
		if !strings.Contains(fixtures[n], "<svg") {
			panic("missing fixture " + n)
		}
	}
}
