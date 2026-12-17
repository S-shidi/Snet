//go:build !windows

package main

import (
	"log"
	"net/http"
	"os"

	"github.com/S-shidi/snet/internal/client"
)

// runDaemon starts the daemon in the foreground. A supervisor (launchd on
// macOS) keeps it alive; /ctl/shutdown exits with code 0 so the supervisor
// does not restart the job.
func runDaemon(cfg *client.Config, configPath, ctlAddr, deviceIDFile, logFilePath string) {
	if os.Geteuid() != 0 {
		log.Printf("warning: not running as root, TUN device creation will fail (tunnel networks stay in retry)")
	}
	d := client.NewDaemonAt(cfg, configPath)
	d.SetDeviceIDFile(deviceIDFile)
	d.SetLogFilePath(logFilePath)
	if err := d.Start(); err != nil {
		log.Printf("start: %v", err)
	}

	log.Printf("snetd daemon control API on %s (pid %d)", ctlAddr, os.Getpid())
	ctlToken, err := client.LoadOrCreateCtlToken(client.CtlTokenPath(configPath))
	if err != nil {
		log.Fatalf("ctl token: %v", err)
	}
	if err := client.ServeCtl(d, ctlToken, ctlAddr, func(_ *http.Server) { os.Exit(0) }); err != nil {
		log.Fatal(err)
	}
}
