package cli

import (
	"fmt"
	"io"

	qrcode "github.com/skip2/go-qrcode"
)

// drawQR renders a QR code with half-block characters: two module rows per
// text row, which stays square on a terminal whose cells are twice as tall as
// they are wide. It goes to stderr so stdout keeps the machine-readable
// result, and a terminal that cannot draw it still has the raw URL.
func drawQR(w io.Writer, content string) error {
	code, err := qrcode.New(content, qrcode.Medium)
	if err != nil {
		return fmt.Errorf("could not draw the qr code (%w); open the url printed below instead", err)
	}
	code.DisableBorder = false
	bitmap := code.Bitmap()
	for r := 0; r < len(bitmap); r += 2 {
		line := make([]rune, 0, len(bitmap[r]))
		for c := range bitmap[r] {
			top := bitmap[r][c]
			bottom := false
			if r+1 < len(bitmap) {
				bottom = bitmap[r+1][c]
			}
			switch {
			case top && bottom:
				line = append(line, '█')
			case top:
				line = append(line, '▀')
			case bottom:
				line = append(line, '▄')
			default:
				line = append(line, ' ')
			}
		}
		fmt.Fprintln(w, string(line))
	}
	return nil
}
