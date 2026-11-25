package server

import (
	"net"
	"net/http"
	"sort"

	"inbetween/internal/httpx"
)

func connection(w http.ResponseWriter, r *http.Request) {
	hosts := []string{}
	interfaces, _ := net.Interfaces()
	for _, device := range interfaces {
		if device.Flags&net.FlagUp == 0 || device.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		addrs, _ := device.Addrs()
		for _, address := range addrs {
			if n, ok := address.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsGlobalUnicast() {
				hosts = append(hosts, n.IP.String())
			}
		}
	}
	sort.SliceStable(hosts, func(i, j int) bool {
		return net.ParseIP(hosts[i]).IsPrivate() && !net.ParseIP(hosts[j]).IsPrivate()
	})
	httpx.JSON(w, http.StatusOK, hosts)
}
