package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/term"

	"inbetween/internal/auth"
	"inbetween/internal/database"
	"inbetween/internal/server"
)

func main() {
	addr := flag.String("addr", ":8787", "HTTP listen address")
	dir := flag.String("data", "data", "movie library directory")
	web := flag.String("web", "frontend/dist", "built Vue frontend directory")
	admin := flag.String("init-admin", "", "initialize the first admin locally and exit (password on stdin)")
	flag.Parse()
	if err := run(*addr, *dir, *web, *admin); err != nil {
		log.Fatal(err)
	}
}

func run(addr, dir, web, admin string) error {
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
	handler, err := server.NewHandler(db, accounts, dir, web)
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	fmt.Printf("同步放映室监听 %s\n", addr)
	return srv.ListenAndServe()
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
