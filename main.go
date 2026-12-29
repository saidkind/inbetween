package main

import (
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/term"

	"inbetween/internal/auth"
	"inbetween/internal/database"
	"inbetween/internal/media"
	"inbetween/internal/server"
)

func main() {
	addr := flag.String("addr", ":8787", "HTTP listen address")
	dir := flag.String("data", "data", "movie library directory")
	web := flag.String("web", "frontend/dist", "built Vue frontend directory")
	checkTranscode := flag.Bool("check-transcode", false, "benchmark single-stream playback transcoding and exit")
	disableQuality := flag.Bool("disable-quality", false, "disable per-viewer quality switching and video download limits")
	admin := flag.String("init-admin", "", "initialize the first admin locally and exit (password on stdin)")
	var direct directConfig
	flag.StringVar(&direct.roomURL, "room-url", "", "public HTTPS room origin exposed by a TCP tunnel; enables TLS on -addr")
	flag.StringVar(&direct.url, "direct-url", "", "public IPv6 HTTPS movie origin, for example https://movies.example.org:9443")
	flag.StringVar(&direct.cert, "direct-cert", "", "shared HTTPS certificate chain (PEM)")
	flag.StringVar(&direct.key, "direct-key", "", "shared HTTPS private key (PEM)")
	flag.Parse()
	if *checkTranscode {
		if err := media.CheckTranscode(os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := run(*addr, *dir, *web, *admin, direct, *disableQuality); err != nil {
		log.Fatal(err)
	}
}

type directConfig struct{ roomURL, url, cert, key string }

func run(addr, dir, web, admin string, config directConfig, disableQuality bool) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	db, err := database.Open(dir)
	if err != nil {
		return err
	}
	defer db.Close()
	accounts, err := auth.New(db)
	if err != nil {
		return err
	}
	if admin != "" {
		if err := initAdmin(accounts, admin); err != nil {
			return err
		}
		fmt.Println("超管账号已创建。")
		return nil
	}
	hasAdmin, err := accounts.HasAdmin()
	if err != nil {
		return err
	}
	if !hasAdmin {
		return errors.New("请先使用相同的数据目录执行 -init-admin admin，设置首个超管账号。")
	}

	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			return fmt.Errorf("请安装包含 ffmpeg 和 ffprobe 的 FFmpeg，并将 %s 加入 PATH", tool)
		}
	}
	if _, err := os.Stat(filepath.Join(web, "index.html")); err != nil {
		return errors.New("找不到前端构建，请先运行 npm --prefix frontend ci 和 npm --prefix frontend run build")
	}
	if _, err := os.Stat(filepath.Join(web, "login", "index.html")); err != nil {
		return errors.New("找不到登录页，请重新构建前端。")
	}
	var room *url.URL
	var direct *server.DirectMedia
	var identity *tls.Config
	if config != (directConfig{}) {
		room, direct, identity, err = config.endpoints(accounts, dir)
		if err != nil {
			if config.roomURL != "" {
				return fmt.Errorf("房间 HTTPS 配置：%w", err)
			}
			log.Printf("IPv6 直连未启用，影片使用原入口：%v", err)
		}
	}
	// Reserve the room port first so an unavailable media port can never take down the room.
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	if direct != nil {
		mediaListener, err := listenDirect(direct.Origin, identity)
		if err != nil {
			log.Printf("IPv6 直连未启用，影片使用原入口：%v", err)
			direct = nil
		} else {
			srv := &http.Server{Handler: direct, ReadHeaderTimeout: 10 * time.Second}
			defer srv.Close()
			go func() {
				if err := srv.Serve(mediaListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
					log.Printf("IPv6 直连已停止：%v", err)
				}
			}()
			fmt.Printf("影片 IPv6 直连入口 %s\n", direct.Origin)
		}
	}
	var publicOrigin string
	if room != nil {
		publicOrigin = room.String()
	}
	handler, err := server.NewRoomHandler(db, accounts, dir, web, direct, publicOrigin, disableQuality)
	if err != nil {
		return err
	}
	fmt.Printf("同步放映室监听 %s\n", addr)
	if host, port, err := net.SplitHostPort(addr); err == nil && (host == "" || host == "0.0.0.0" || host == "::") {
		for _, ip := range server.LANAddresses() {
			fmt.Printf("局域网地址 http://%s:%s\n", ip, port)
		}
	}
	if room != nil {
		fmt.Printf("房间 HTTPS 入口 %s\n", publicOrigin)
		return serveRoomTLS(listener, handler, room, identity)
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	return srv.Serve(listener)
}

func initAdmin(a *auth.Service, name string) error {
	var password []byte
	var err error
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprint(os.Stderr, "设置超管密码（输入隐藏）：")
		password, err = term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
	} else {
		password, err = io.ReadAll(io.LimitReader(os.Stdin, 75))
	}
	if err != nil {
		return err
	}
	_, err = a.Bootstrap(name, strings.TrimSuffix(strings.TrimSuffix(string(password), "\n"), "\r"))
	return err
}
