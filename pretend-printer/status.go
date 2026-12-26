package main

import (
	"encoding/json"
	"io"
	"log"
	"net"
	"os"
	"sync"
	"time"
)

var ctlFile string

func control() map[string]any {
	m := map[string]any{}
	b, _ := os.ReadFile(ctlFile)
	json.Unmarshal(b, &m)
	return m
}
func ctl(k string) any { return control()[k] }

const report = `{"command":"push_status","gcode_state":"RUNNING","mc_percent":49,"mc_remaining_time":117,"layer_num":59,"total_layer_num":120,
"stg_cur":0,"subtask_name":"Desk clock, plate 1","print_error":0,"hms":[],
"device":{"extruder":{"state":33042,"info":[{"id":0,"temp":38},{"id":1,"temp":14418140}]},"bed":{"info":{"temp":3604535}},"ctc":{"info":{"temp":31}}},
"ams":{"tray_now":"2","ams":[{"id":"0","humidity":"4","humidity_raw":"21","temp":"27.6","tray":[
{"id":"0","tray_type":"PLA","tray_color":"161616FF","remain":80},{"id":"1","tray_type":"PLA","tray_color":"C12E1FFF","remain":45},
{"id":"2","tray_type":"PETG","tray_color":"E8E4DCFF","remain":62},{"id":"3","tray_type":"PLA","tray_color":"E4B45BFF","remain":-1}]}]}}`

func status(l net.Listener, code string) {
	for {
		x, err := l.Accept()
		if err != nil {
			return
		}
		go serve(x, code)
	}
}

func packet(kind byte, body []byte) []byte {
	out := []byte{kind}
	for n := len(body); ; {
		d := byte(n % 128)
		n /= 128
		if n > 0 {
			d |= 128
		}
		out = append(out, d)
		if n == 0 {
			break
		}
	}
	return append(out, body...)
}

func read(r io.Reader) (byte, []byte, error) {
	one := make([]byte, 1)
	if _, err := io.ReadFull(r, one); err != nil {
		return 0, nil, err
	}
	kind, n, shift := one[0], 0, 0
	for {
		if _, err := io.ReadFull(r, one); err != nil {
			return 0, nil, err
		}
		n |= int(one[0]&127) << shift
		shift += 7
		if one[0] < 128 {
			break
		}
	}
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return kind, b, err
}

func str(b []byte) (string, []byte) {
	n := int(b[0])<<8 | int(b[1])
	return string(b[2 : 2+n]), b[2+n:]
}

func serve(x net.Conn, code string) {
	defer x.Close()
	kind, b, err := read(x)
	if err != nil || kind>>4 != 1 {
		return
	}
	_, rest := str(b[10:])
	user, rest := str(rest)
	pass, _ := str(rest)
	if user != "bblp" || pass != code {
		x.Write([]byte{0x20, 2, 0, 5})
		log.Print("status refused: login")
		return
	}
	x.Write([]byte{0x20, 2, 0, 0})
	log.Print("status open")
	defer log.Print("status closed")
	var mu sync.Mutex
	for {
		kind, b, err := read(x)
		if err != nil {
			return
		}
		switch kind >> 4 {
		case 8:
			topic, _ := str(b[2:])
			mu.Lock()
			x.Write([]byte{0x90, 3, b[0], b[1], 0})
			mu.Unlock()
			go func() {
				for {
					var r map[string]any
					json.Unmarshal([]byte(report), &r)
					for k, v := range control() {
						r[k] = v
					}
					j, _ := json.Marshal(map[string]any{"print": r})
					if ctl("quiet") == nil {
						mu.Lock()
						_, err := x.Write(packet(0x30, append([]byte{byte(len(topic) >> 8), byte(len(topic))}, append([]byte(topic), j...)...)))
						mu.Unlock()
						if err != nil {
							return
						}
					}
					time.Sleep(time.Second)
				}
			}()
		case 12:
			mu.Lock()
			x.Write([]byte{0xd0, 0})
			mu.Unlock()
		case 14:
			return
		}
	}
}
