// ha-link (spike): put a device on a Datum Connect gVPC network with
// connect-go's userspace stack. No TUN interface, no root, runs on Linux,
// macOS and Windows.
//
//	ha-link keygen -key FILE
//	ha-link enroll -key FILE -project P -name N -network NET [-gateway GW] -out CONFIG
//	ha-link enroll -pubkey HEX ...      (enroll a device whose key never leaves it)
//	ha-link serve  -key FILE -config CONFIG -port 80 -forward 127.0.0.1:80
//	ha-link local  -key FILE -config CONFIG -listen 127.0.0.1:8123 -to [ADDR]:80
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "keygen":
		err = cmdKeygen(os.Args[2:])
	case "enroll":
		err = cmdEnroll(os.Args[2:])
	case "serve":
		err = cmdServe(os.Args[2:])
	case "local":
		err = cmdLocal(os.Args[2:])
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ha-link:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage: ha-link keygen|enroll|serve|local [flags]   (ha-link CMD -h for flags)`)
	os.Exit(2)
}
