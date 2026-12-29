// Alpine release mirror. Run revsync seed 1.1.2 /path/to/verified-feed, then revsync serve.
package main

import (
	"github.com/lejianwen/rustdesk-api/v2/http/controller/updates"
	"log"
	"os"
)

func main() {
	if err := updates.RunMirror("/srv/rustdeskrev/published", "/run/rev-sync/control.sock", os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}
