# 在 Windows 上使用 RX 6750 XT 转码

在装有 RX 6750 XT 的电脑上运行放映室服务，并在这台电脑的片库里添加影片。本地浏览器选择「原画」，远端观看者选择 2 或 3 Mbps。这样只有远端观看需要实时转码。若服务仍在 Mac 上运行，Windows 浏览器只能使用自己的显卡播放画面，Mac 不会把转码任务发给它。

## 上传影片时的硬件加速

上传后在片库展开「文件信息」。以 1080p、10 位 AV1 SDR 为例，服务先用当前文件试转最多 12 帧，校验能解码出 8 位 H.264 画面且尺寸不变。优先使用 D3D11VA 硬解和 `scale_d3d11`，也会尝试 `vpp_amf` 做 GPU 格式转换。部分驱动无法在 GPU 上把 10 位 P010 画面转为 NV12 时，会改用 D3D11VA 硬解、CPU 转换和 AMF 编码。AV1 在 D3D11VA 下显式选用 FFmpeg 原生解码器并增加 10 个硬件表面。[AMD 的 FFmpeg 硬件加速说明](https://github.com/GPUOpen-LibrariesAndSDKs/AMF/wiki/FFmpeg-and-AMF-HW-Acceleration)

- 出现「D3D11VA 硬件解码」或「AMF 硬件解码」及「AMD AMF 硬件编码」说明启用了 GPU 视频处理。10 位片源可能由 CPU 完成 P010 到 NV12 的格式转换。音轨、封装和文件读写仍需 CPU 和磁盘参与。
- 出现「软件解码」及「AMD AMF 硬件编码」说明当前输入或驱动未能启用 GPU 解码。HDR、全范围色彩及需要填充奇数尺寸的片源会沿用原处理方式。
- 出现「保留视频编码」说明视频直接复制，进度取决于音轨处理和磁盘读写。

比较速度时用同一片源，保持并发任务数一致，等速度稳定后查看 fps 和倍速。下文的实时转码自检使用放映中的画质档位，入库结果以实际上传任务为准。

## 准备

从 GitHub 克隆源码的用户请按 [项目启动说明](../README.md#启动) 构建前端并初始化账号，把 FFmpeg 加入系统 `PATH`。在项目根目录运行 `go run . -check-transcode` 即可自检，运行 `go run .` 可启动服务。下文的 `.cmd` 脚本仅适用于已打包的 Windows 版本。

1. 把 Windows x64 包解压到可写目录。保留 `inbetween.exe`、`frontend` 和三个 `.cmd` 文件的相对位置。
2. 安装或更新 [AMD RX 6750 XT 显卡驱动](https://www.amd.com/en/support/downloads/drivers.html/graphics/radeon-rx/radeon-rx-6000-series/amd-radeon-rx-6750-xt.html)。
3. 安装带 `h264_amf`、`libx264` 和 AAC 的 Windows 版 FFmpeg。可以从 [FFmpeg 下载页](https://ffmpeg.org/download.html) 进入 [Gyan 的 Windows 构建页](https://www.gyan.dev/ffmpeg/builds/)。解压后把 `bin` 目录放到下面的位置，或将它加入系统 `PATH`。压缩包中未附带 FFmpeg 和驱动。

```text
inbetween.exe
check.cmd
init-admin.cmd
start.cmd
frontend\dist\index.html
ffmpeg\bin\ffmpeg.exe
ffmpeg\bin\ffprobe.exe
```

## 先测一路

双击 `check.cmd`。自检使用临时的 30 秒 1080p、30 帧 H.264 无声测试片，依次测试 720p 2 Mbps、1080p 3 Mbps。若 FFmpeg 含 10 位 libx265，自检还会生成一段 12 秒的 4K H.265 10 位 HDR PQ 测试片，验证硬件解码、缩放、色调映射和 H.264 分片输出。生成这段测试片需要 libx265，播放已有 H.265 影片无需该编码器。自检不会启动服务或打开片库。结果里的首片耗时从开始转码计时，转码倍速不含网络传输。1× 是刚好赶上播放，建议选择至少达到 1.3× 的档位。实际速度还会受片源、音频处理和显卡负载影响。

| 自检结果 | 实际分工 |
| --- | --- |
| `h264_amf` 和 `d3d11` 或 `amf` | 显卡解码、缩放、编码 |
| `h264_amf` 和 `d3d11-cpu` | 显卡解码和编码，CPU 缩放 |
| `h264_amf` 和「CPU 解码和缩放」 | 显卡编码 |
| `libx264` | CPU 软件编码 |

服务会依次测试 D3D11、AMF、显卡解码配合 CPU 缩放，最后尝试仅硬件编码。部分 FFmpeg 构建缺少 `scale_d3d11` 或 `vpp_amf`，仍可使用其他通过测试的方式。若没有用上 AMD 编码，请先检查驱动和 FFmpeg 版本。可以在 PowerShell 运行下列命令，使用系统 PATH 时去掉 `.\ffmpeg\bin\` 前缀。

```powershell
.\ffmpeg\bin\ffmpeg.exe -hide_banner -encoders | findstr "h264_amf libx264"
.\ffmpeg\bin\ffmpeg.exe -hide_banner -filters | findstr "scale_d3d11 vpp_amf"
```

更换 FFmpeg 或驱动后，重新运行自检并重启 Windows 服务。技术细节见 [AMD 的 FFmpeg 硬件加速说明](https://github.com/GPUOpen-LibrariesAndSDKs/AMF/wiki/FFmpeg-and-AMF-HW-Acceleration)。

## 开始放映

1. 新片库只需双击一次 `init-admin.cmd`，为 `admin` 设置密码。已有管理员的片库可跳过。
2. 双击 `start.cmd`，保留命令窗口。浏览器打开[本机放映室](http://localhost:8787)，登录后上传影片。默认数据保存在解压目录下的 `data` 中。此包不含 Mac 上的片库、账号、证书和隧道配置。
3. 让朋友连接这台 Windows 电脑的放映室。跨网观看需另行将 HTTPS 入口指向这台电脑。远端选低码率后，在「画质与带宽」确认当前使用的编码方式、首片耗时和倍速。原画播放不启动实时转码。

## 片源和转码范围

支持已建立索引的 H.264 和 H.265，最高 4096 × 2160、10 至 60 帧、8 位或 10 位 4:2:0。转码输出最高 1080p、8 位 H.264，原画保持不变。首次打开新片源的画质面板时，服务器会短暂测速，选择达到 1.3 倍速的输出分辨率。不支持 H.265 或只有声音的观看端可以点击「选择 H.264 转码画质」。

PQ 和 HLG 片源通过色调映射转为 BT.709 SDR。显卡可以先解码和缩放，CPU 负责色调映射，再交给显卡编码。请使用支持 `scale` 感知色调映射或包含 `zscale` 和 `tonemap` 的 FFmpeg。若缺少这些功能，或杜比视界片源没有兼容的基础画面，服务会保留原画并提示原因。

每个新转码任务仅在首个视频分片发布前允许自动回退。已经发出视频分片后如果出现异常，播放器会提示重试，避免在同一条时间轴中重新拼接已播过的片段。
