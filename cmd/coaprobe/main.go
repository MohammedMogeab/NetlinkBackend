package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/MohammedMogeab/NetlinkBackend/internal/coa"
)

func main() {
	addr, secret, sess := os.Args[1], os.Args[2], os.Args[3]
	c := coa.New()
	c.Timeout = 4 * time.Second
	c.Retries = 1

	for _, nas := range []string{os.Args[4], "WRONG-NAS-ON-PURPOSE"} {
		start := time.Now()
		err := c.Disconnect(context.Background(),
			coa.Target{Addr: addr, NASIdentifier: nas, Secret: secret}, sess)
		fmt.Printf("NAS=%-24s took=%-8s err=%v\n", nas, time.Since(start).Round(time.Millisecond), err)
	}
}
