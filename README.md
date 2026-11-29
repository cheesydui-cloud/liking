# liking

简单、稳定的代理面板：主控 + 节点 Agent。默认 **Xray**，Hysteria2 / AnyTLS 走 **sing-box**，Mieru 走 **mita**。

一条线路 = 一个入站 = 一个出口。一人一套餐。默认端口 **8899**。

仓库：<https://github.com/cheesydui-cloud/liking>

## 能做什么

- 管理员登录、服务器（机器卡片：实时上下行、健康、一键升级 / 卸载 Agent、轮换令牌）、节点（按服务器分组、协议入站）、反向 WSS 纳管 Agent；公开地址可从 Cloudflare 拉取已托管域名
- 设置分 Tab：面板、分流、证书、备份、安全、账号、审计。分流绑定 Clash Meta / sing-box 规则（极简 / 均衡 / 完整 / 自定义，规则集来自 MetaCubeX）；用户页可单独改。证书：Cloudflare DNS 申请 Let's Encrypt（支持泛域名，域名不必指向面板）、自签、上传 PEM；到期前自动续期。面板可选 HTTPS（选证书后重启服务）。账号可改用户名、密码和 TOTP。备份可加密 `.lkb1`、定时保留 N 份。管理员 IP 白名单、操作审计
- 入站：VLESS+REALITY、VLESS+REALITY+Vision、VLESS+XHTTP+TLS、VLESS+XHTTP+REALITY、Trojan+TLS、SS2022、AnyTLS+TLS、Hysteria2、Mieru；第一次下发时节点自动安装对应内核。增加节点按协议给 dest / SNI / 指纹 / TLS 1.3 等选项；REALITY dest 不能指向本机。Hysteria2 监听 UDP，要证书，不能当链式落地
- 用户 / 套餐（一人一套餐；套餐必须勾选节点，不选则没有节点；列表显示节点数量和机器名）；到期或超量从内核配置摘掉客户端。Agent 采集 Xray / AnyTLS / Mieru 用户流量；管理端「流量」按日、用户、节点统计，计费按套餐方向和节点倍率
- 开户随机密码、用户编辑（用户名 / 套餐 / 到期 / 流量 / 登录密码）、流量进度、订阅二维码 / Clash·sing-box 导入。用户卡片可设访问限制：节点侧禁止谷歌 / 油管 / TikTok / 自定义域名，任意客户端生效
- 节点页「复制」给出协议链接（VLESS `vless://`，Mieru 为小火箭 `mierus://…?udp=&port=&profile=default#节点名`）。「参数」查看公钥 / short_id
- 链式转发：业务 → 中转，入口 → 落地。落地可以是本面板节点、SK5，或 IP+端口（dokodemo-door，不进订阅）。**Mieru / AnyTLS / Hysteria2 不能当链式落地**；Mieru 和 Hysteria2 可以直出，也可以当链式入口
- 管理端：侧栏分组、列表优先、弹窗创建/编辑（对照妙妙屋的操作习惯，不搬偷自己 / Nginx / TG / 十二套模板）

## 一键安装面板

需 root、systemd、linux/amd64 或 arm64。

```bash
bash <(curl -fsSL https://raw.githubusercontent.com/cheesydui-cloud/liking/main/install.sh)
```

自定义端口与首装密码：

```bash
bash <(curl -fsSL https://raw.githubusercontent.com/cheesydui-cloud/liking/main/install.sh) \
  server --addr 127.0.0.1:8899 --bootstrap-admin-password '改成你的密码'
```

离线 / 内网把 Release 文件放到同一目录后：

```bash
bash install.sh server --from-dir ./dist --bootstrap-admin-password '改成你的密码'
```

国内拉 GitHub 失败时加镜像：

```bash
bash <(curl -fsSL https://gh-proxy.com/https://raw.githubusercontent.com/cheesydui-cloud/liking/main/install.sh) \
  --gh-proxy https://gh-proxy.com/
```

浏览器打开安装结束时打印的地址。首次安装会打印用户名 `admin` 和密码；未指定时随机生成。忘记密码：`liking-upgrade reset-password`。配置下发失败会显示在「服务器」页。

## 用 Docker 安装

没有 systemd，或想把面板放在容器里，用 docker 模式。需要 root 和 Docker。脚本下载发布包后在本机构建 `liking:panel`，不拉取基础镜像。

```bash
bash <(curl -fsSL https://gh-proxy.com/https://raw.githubusercontent.com/cheesydui-cloud/liking/main/install.sh) \
  docker --gh-proxy https://gh-proxy.com/ --bootstrap-admin-password '改成你的密码'
```

默认只在宿主机 `127.0.0.1:8899` 发布。数据在 `/var/lib/liking`。构建目录在 `/opt/liking-docker`。挂上 Docker 套接字之后，设置页可以自己升级。不想让容器操作宿主机 Docker 时加 `--no-sock`，以后在宿主机执行 `liking-upgrade docker`。

已有这份安装、又没有 systemd 服务时，直接 `liking-upgrade` 也会走容器。对所有地址开放端口用 `--addr 0.0.0.0:8899`。这种发布方式不信任转发头。

1Panel 里想点容器后面的升级，镜像用 Docker Hub 上的 `duqiqiang/liking:latest`。数据目录、端口和原来的挂载保持不动。第一次把容器镜像从 `liking:panel` 改成 `duqiqiang/liking:latest` 并重建。之后每次发版都会推送 `:latest`，在容器那一行点升级即可。

## 升级

```bash
liking-upgrade
```

指定版本：

```bash
liking-upgrade --release v0.3.59
```

Docker 安装之后同样用 `liking-upgrade`。要钉版本就写成 `liking-upgrade docker --release v0.3.59`。

只更新安装脚本本身：

```bash
liking-upgrade update-script
```

## 卸载

```bash
liking-uninstall
```

连数据库一起删：

```bash
liking-uninstall --purge
```

重置管理员密码：

```bash
liking-upgrade reset-password --password '新密码'
```

## 安装节点 Agent

在面板「服务器」里添加机器，复制一键命令，到节点上以 root 执行。Agent 从面板下载，不访问 GitHub。

明文 http 控制信道需要 `--insecure`（命令里会自动带上）。

节点按入站协议自行把内核放到 PATH：

| 协议 | 内核 |
|------|------|
| VLESS / Trojan / SS2022 | `xray` |
| AnyTLS | `sing-box` ≥ 1.12 |
| Mieru | `mita` |

Agent 只在有对应入站时才拉起该内核。数据目录：`/var/lib/liking/agent`。

升级面板后，同机 Agent 会随 `liking-upgrade` 重启；其它机器在「服务器」点一键升级，或再执行一次安装命令。入站端口可自定义；443 已被占用时改用 8443 或其它空闲口。

## 本地开发

需要 Go 1.25+ 和 Node 20+。

```bash
make run
```

首次启动会打印 `admin` 密码。打开 `http://127.0.0.1:8899`。

```bash
./bin/liking-agent --connect ws://127.0.0.1:8899/v1/agents --token <服务器 token> --dir ./data/agent --insecure-connect
```

## 明确不做

Nginx 偷自己、联邦、把面板搬进 Telegram（告警和自助查询除外）、十二套客户端模板、fork Xray 做 AnyTLS、把 Mieru 当链式落地。
