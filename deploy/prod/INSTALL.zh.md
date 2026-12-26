# 生产环境安装 Flame

[English](INSTALL.md) | 中文

面向一台没有工具链的机器，一条命令一条命令地装。设计推理在
[`nexus/docs/deployment.zh.md`](../../nexus/docs/deployment.zh.md)，验收检查在
[`nexus/docs/deployment-runbook.zh.md`](../../nexus/docs/deployment-runbook.zh.md)；本文只回答「按什么顺序敲哪条命令」：
**先装一台（tier 1），再让同一套安装长到多台，不需要重装。**

下文 `<owner>` 是发布镜像的 GitHub 账号；本仓库是 `buffalo-xi`。
下文 `<tag>` 是 release tag，必须**按发布值原样使用，`v` 前缀要带上**：同一个字符串同时是镜像 tag、release 目录名、
tar 包名和 `FLAME_TAG`，而 `install.sh` 与 `release.sh` 都不会替你加或去掉前缀。

## 0. 机器要求

| | |
|---|---|
| 架构 | `linux/amd64`（发布的镜像只有 amd64） |
| 权限 | root，systemd |
| 运行时 | Docker Engine 20.10+ 与 Compose **v2** 插件——compose 文件用了顶层 `name:`、`profiles` 和 `host-gateway` |
| 网络 | 能访问 `github.com`、`ghcr.io`、`docker.io`、`docker.litellm.ai`；离线包（§1b）一个都不需要 |
| 浏览器 | 宿主 `PATH` 上有 Chromium 或 Google Chrome——`browserd` 驱动的是宿主浏览器，安装器不会替你装（见 §7） |
| 端口 | `27001` 空闲（`27443` 会发布端口，但只有证书就位才监听）；执行器监听的是 `0.0.0.0:27081` / `0.0.0.0:27091`，不要暴露到公网 |
| 存储 | `/srv/flame/data` 在本机文件系统上，属主 uid 1000（从 tier 2 起改为共享挂载） |
| 内核 | docker 模式：沙箱里要跑容器，daemon 必须允许嵌套 Docker；nsjail 模式：改用 cgroup v2（§4） |

## 1. 拿到产物

两条路选一条，最后都落在同一个 `/srv/flame/dist`——下面所有命令都在那里执行。

### 1a. 从 Release 取（需要 `ghcr.io`）

tag 从仓库的 Releases 页面取当前值，替换下面命令里的 `v2026.11.25`；本仓库可直接复制的是：

```bash
mkdir -p /srv/flame/dist && cd /srv/flame/dist
curl -fLO https://github.com/buffalo-xi/flame/releases/download/v2026.11.25/flame-prod-v2026.11.25.tar.gz
curl -fLO https://github.com/buffalo-xi/flame/releases/download/v2026.11.25/SHA256SUMS
sha256sum -c SHA256SUMS
tar -xzf flame-prod-v2026.11.25.tar.gz
```

这个 tar 包是部署的**宿主侧那一半**：两个做不成容器的执行器二进制（`sandboxd`、`browserd`）加上
`browserhost` / `codehost`、systemd units、配置模板和这些脚本；四个运行时镜像（nexus、gateway、web、sandbox）
来自 GHCR，`base` 只在构建期用。

### 1b. 离线（目标机既不需要 registry 也不需要外网）

在一台装了 Go、Node、Docker 的构建机上：

```bash
cd deploy/prod
./scripts/release.sh --tag v2026.11.25       # 产物 + 镜像 + 两个 tar 包 + SHA256SUMS
```

把 `release/` 拷到目标机、在目标机解开，然后在第 2.2 步用 `--images` 代替 `--registry`。离线包连四个上游镜像
（consul、postgres、redis、litellm）一起带上。构建用的 tag 必须与传给 `install.sh` 的**完全同一串**：`release.sh`
把它烙进镜像 tag、目录名和包名，所以按不带 `v` 的 tag 构建出的包，按带 `v` 的 tag 装不上。

## 2. 单机（tier 1）

数据面、应用面、两个执行器，全部在一台机器上。

### 2.1 预检（不改任何东西）

```bash
sudo ./scripts/install.sh --tag v2026.11.25 --check --registry ghcr.io/<owner>/flame
```

它会检查 Docker、compose 插件、openssl、uid 1000 是否可用、存储挂载与端口冲突，并逐个到 registry 解析镜像
manifest（不拉取）。先把每一条 `FAIL` 修掉再往下走；`warn` 只是提示（PATH 里没有 Chromium、端口被上一次安装
占着……）。

### 2.2 放置 release

```bash
sudo ./scripts/install.sh --tag v2026.11.25 --registry ghcr.io/<owner>/flame
# 走离线包时改为：
# sudo ./scripts/install.sh --tag v2026.11.25 --images /srv/flame/dist
```

这一步拉四个运行时镜像，放置 `/opt/flame/releases/<tag>` 并把 `/opt/flame/current` 指向它，写
`/etc/flame/flame.env`（0600，含新生成的密钥），渲染四份服务配置和 `redis.conf`，安装 `/usr/local/bin/flame`
与 units，**不启动任何东西**。

`nexus.yaml` 是第五份配置，也是唯一**原样拷贝**的配置（其余都渲染），因为 nexus 自己从环境变量展开里面的 `${VAR}`
占位符。`install.sh` 会安装它，已存在则保留；只有 `--force-config` 会覆盖它。

### 2.3 按顺序启动

启动顺序即安装顺序：数据面 → schema → seed → 执行器 → 应用面。

```bash
flame up -d consul postgres redis litellm     # 数据面
./scripts/migrate.sh --check                  # SQL 文件集必须与执行清单一致
./scripts/migrate.sh
flame --profile jobs run --rm bootstrap       # 写出 /etc/flame/initial-credentials.txt（0600）
systemctl start flame-sandboxd flame-browserd # 两个裸机执行器
flame up -d                                   # nexus、两个网关、web
flame ps
./scripts/health.sh                           # 验收：失败项会被点名
```

`install.sh` 已经把 units 设成开机启用，留给你的只有 `systemctl start`，而且要等 schema 与 seed 就位之后再敲。

三条判据说明装成了：`flame ps` 列出六个容器、`/etc/flame/initial-credentials.txt` 存在、
`systemctl is-active flame-sandboxd flame-browserd` 打印两次 `active`。

### 2.4 首次登录

打开 `http://<host>:27001`。

| | |
|---|---|
| 平台管理员 | `plat` / `12345678` |
| 租户管理员（`t0`） | `primary` / `12345678` |

这是 seed 的 PoC 账号。**立刻改密码并轮换 `FLAME_API_KEY`**——两者都在 `/etc/flame/flame.env` 里，该文件是 `0600`、
属主 root，所以读写都要 `sudo`（例如 `sudo grep FLAME_API_KEY /etc/flame/flame.env`）；直接 `cat` 会报
`permission denied`。各供应商的 API key 在控制台里添加，所有模型调用都经过 LiteLLM。

## 3. 长到多台

任何地方都不需要重装：同一份 release、同一批镜像，改 `/etc/flame/flame.env` 里的几行。加第一台执行器节点
的前提是共享存储已经挂好，因为沙箱写下的文件要由应用面去读。

| | tier 1（本文） | tier 2（加执行器） | tier 3（容器拆分） |
|---|---|---|---|
| 数据面、nexus、网关 | 一台 | 同一台 | 分散到多台 |
| `sandboxd` / `browserd` | 同一台 | 额外机器，裸机 | 同 tier 2 |
| `FLAME_BIND_IP` | `127.0.0.1` | 本机内网 IP | 同左 |
| `FLAME_CONSUL_ADDR_HOST` | `127.0.0.1:8500` | `<第一台>:8500` | 同左 |
| `COMPOSE_FILE` | `compose.yaml` | 不变 | `compose.yaml:compose.multi-host.yaml` |
| `/srv/flame/data` | 本地目录 | **共享挂载，同一路径，uid 1000** | 同左 |

### 3.1 加一台执行器节点（tier 1 → 2）

在第一台上，别再把 Consul 留在回环地址：

```bash
# /etc/flame/flame.env：FLAME_BIND_IP=<本机内网 IP>、FLAME_CONSUL_ADDR_HOST=<本机内网 IP>:8500
flame up -d consul                                   # 重建容器让新监听生效；卷里的目录数据不丢
curl -s "http://<第一台>:8500/v1/status/leader"      # 先证明能连通，再动新节点
```

网关不用改：服务发现是从 Consul pull 的，新执行器在下一次 pull（≤ 5 秒）就加入。

在新机器上：

```bash
# 装 docker、同样的 /srv/flame/data 挂载、flame 用户（uid 1000），以及 /opt/flame/current/bin
# （只要二进制——容器、compose 文件、SQL 都留在第一台；nsjail 节点还要 scripts/rootfs.sh 与 scripts/lib.sh，见 §4.4）
install -d -o flame -g flame /var/lib/flame/sandboxd/tmp
# 从第一台拷 /etc/flame/sandboxd.yaml，把 registry.address 改成 <第一台>:8500；
# registry.service_addr 留空——它由 listen 推导，注册 ID 跟着地址走
systemctl enable --now flame-sandboxd
```

docker 模式下 `sandboxd` 会在这台机器上起 `flame/sandbox:<tag>` 容器，但它自己不会去拉镜像：要么让这台机器能
访问 GHCR（镜像名来自 `sandboxd.yaml`，即 `FLAME_IMAGE_NS` 加 `FLAME_TAG`），要么用
`./scripts/images.sh load --dir /srv/flame/dist` 从离线包导入。nsjail 模式的节点不要镜像，它要的是 rootfs（§4.4）。

防火墙：新节点 → 第一台 `8500`（注册）；第一台以及各网关节点 → 新节点 `27081`（健康检查与流量）。

确认目录是**变多**而不是把旧条目替换掉：

```bash
curl -s "http://<第一台>:8500/v1/health/service/sandboxd?passing=1"
```

这个返回是**一个已注册 `sandboxd` 实例一个数组元素**——每个元素里是 `Node`、`Service`，以及属于该实例的 `Checks`
数组。tier 1 应该是长度 1、带两个检查（`serfHealth` 加服务检查）；`"Service"` 在这一个元素里会出现两次（一次是条目
键，一次是服务名段），所以按它计数并不能说明注册了几个实例。

回滚：在新节点上 `systemctl disable --now flame-sandboxd`。

### 3.2 拆分容器（tier 2 → 3）

前提：`/srv/flame/data` 已经在所有机器上是同一个目录。否则某个副本只服务一半文件，直到某次下载 404 才会被
发现。

tier 3 也不是重写——第一台把其它机器需要的东西对外开放，每台新机器只需要一份 env、一份配置和镜像（不需要
release 目录）：

```bash
# 第一台 —— /etc/flame/flame.env：COMPOSE_FILE=compose.yaml:compose.multi-host.yaml
flame up -d
```

这个 overlay 只加 `ports`，而且只加真正拆开的那些：PostgreSQL `5432`、Redis `6379`、LiteLLM `4000` 是默认
打开的，因为 nexus 通常不在数据库那台机器上；`nexus` `27006`、`sandboxg` `27080`、`browserg` `27090` 是注释
掉的——只为真正分开的那台机器取消对应注释，因为对外发布端口是防火墙决策，不是默认值。

新的 nexus 主机要把 `config/nexus.yaml` 里的 `db.host`、`redis.addr`、`litellm.host`、`sandbox.url`、
`browser.url` 指向第一台的内网地址。三个值必须在所有机器上一致：`JWT_SECRET`、`FLAME_VALUE_KEY`、
`LITELLM_SALT_KEY`。

已知边界：tier 3 有产物但**没有做过端到端验证**；经过验证的是 tier 1 与 tier 2。tier 3 也没有编排产物——
每台机器起哪几个服务目前仍是手工选择。

## 4. 可选：nsjail 隔离模式

docker 模式把每个沙箱跑成宿主 daemon 上的一个容器。nsjail 换成「被关起来的进程」：不要 daemon、运行时不需要镜像，
也不存在嵌套 Docker 的问题——但它换了一种代价：一个 **setuid** 的二进制、cgroup v2，以及一份要从同一个沙箱镜像里
导出的 rootfs。模式写在某一台机器的 `/etc/flame/sandboxd.yaml` 里，所以同一个池子里可以混用；按机器选，不按部署选。

WSL 主机里只支持 **WSL2**：WSL1 只是系统调用转译层，没有自己的 Linux 内核，不存在 cgroup v2 与命名空间，nsjail
根本跑不起来；`rootfs.sh` 与 `install.sh --check` 都会直接拒绝 WSL1。

**动手之前先确认 setuid 生效。** unit 以 `flame` 身份运行 `sandboxd`，nsjail 只有在它是 setuid root 时才能免特权地建
挂载树。有些宿主不认 setuid 位——本文实测过的就是 WSL2，挂在 `nosuid` 文件系统上同理——此时 nsjail 退化成非特权 user
namespace，命名空间里的 uid 0 映射到宿主 uid 1000。这个回退可以用，但对 rootfs 多一个要求（§4.2）：rootfs 根目录
必须属于组 `1000` 且组可写，nsjail 才能以 uid 1000 在根下创建挂载点。`./scripts/rootfs.sh` 每次导出都会自动设好，
`install.sh --check` 会校验；setuid 生效的机器上 rootfs 保持 `root:root 0755`，不需要任何额外操作。

如果回退模式连每次运行的暂存目录 `/run/user/<uid>/nsjail/root` 都建不了（例如 `flame` 没有用户会话），那么带挂载的
调用（nexus 的 `/workspace`）仍然会失败，而 `/v1/code` 照常工作：

```
createMountTarget():161 mkdir('/run/user/<uid>/nsjail/root//workspace'): Permission denied
```

这种情况下这个模式不适合这台机器：保持 `mode: docker`，把 nsjail 放到 setuid 生效、或回退模式能创建暂存目录的机器上
跑（例如正规 Linux，或为 `flame` 提供了用户会话的 WSL2 发行版）。

确认宿主属于哪种形态；脚本分支用的是同一个探针（`lib.sh` 的 `nsjail_unprivileged`，用一份临时 setuid 的
`/usr/bin/id` 以 uid 1000 运行）：

```bash
sudo cp /bin/sh /usr/local/bin/nsjail-setuid-probe
sudo chmod 4755 /usr/local/bin/nsjail-setuid-probe
runuser -u flame -- /usr/local/bin/nsjail-setuid-probe -c 'id -u'   # 0 = setuid 生效；打印调用者 uid = 不生效
sudo rm -f /usr/local/bin/nsjail-setuid-probe
```

打印 `0` 是正规 Linux：不需要再做任何事。打印调用者自己的 uid 是非特权回退（WSL2 / `nosuid`）：rootfs 根目录需要
组 `1000`、模式 `0775`——由 `rootfs.sh` 自动设置、`install.sh --check` 校验（§4.2）。

### 4.1 nsjail 节点需要什么

| | |
|---|---|
| `nsjail` | 从源码编译（Ubuntu 26.04 不打包它），并以 **setuid root** 安装——它要在 `sandboxd` 仍以 `flame` 身份运行时创建命名空间 |
| cgroup v2 | `stat -fc %T /sys/fs/cgroup` 输出 `cgroup2fs`；内存限制走 `--cgroup_mem_max` |
| rootfs | `/opt/flame/rootfs/<tag>`，从 `flame/sandbox:<tag>` 导出——一个镜像世代一份，约 600 MB；其根目录的属组/模式由脚本按宿主形态设置（§4.2） |
| `codehost` | 在上面那份 rootfs 里的 `/usr/local/bin/codehost`，来自同一镜像，不要手工拷贝 |
| `/dev` | rootfs 里要有 `null`、`zero`、`random`、`urandom`、`tty`——`docker export` 一个都不带（`codehost` 每 fork 一个子进程都要打开 `/dev/null`） |

```bash
sudo apt install -y bison flex libprotobuf-dev protobuf-compiler libnl-3-dev libnl-route-3-dev libcap-dev pkg-config
git clone https://github.com/google/nsjail && cd nsjail && make
sudo install -o root -g root -m 0755 nsjail /usr/local/bin/nsjail
sudo chmod 4755 /usr/local/bin/nsjail     # setuid root：没有这一位，非 root 调用方创建不了命名空间
stat -c %a /usr/local/bin/nsjail          # 应当是 4755 而不是 755——要查，不要假定
stat -fc %T /sys/fs/cgroup                # cgroup2fs，否则这台机器不适合这个模式
```

`install -m 4755 -o root -g root …` 看起来对，实际得到 `0755`：拷贝的最后一步是 `chown`，而内核只要属主变化就会
清掉 setuid。可靠写法只有两条命令（或拷贝后补一次 `chmod`），这也是上面那行 `stat -c %a` 属于步骤的一部分的原因。
在允许非特权 user namespace 的内核上，没有这一位 nsjail 照样能跑——所以「setuid 悄悄丢了」会在本机测试里活下来，
到加固过的生产机上才失败。

`install.sh --check` 会读这台机器的 `/etc/flame/sandboxd.yaml`：还写着 `mode: docker` 时，缺 `nsjail` 只是 **warn**；
一旦写成 `nsjail`，同一条命令会在缺二进制、rootfs 缺失或世代不对、设备节点缺失、cgroup v1、WSL1，以及在 nsjail
只能以非特权方式运行（WSL2 / `nosuid`）时 rootfs 根目录不是 group `1000` 模式 `0775` 上 **FAIL**。所以它也是
这个模式的验收检查。

### 4.2 单机怎么做

导出只有一条命令。tag 与镜像命名空间它自己从 `/etc/flame/flame.env` 读，做 `docker create` / `docker export`，
补上 `docker export` 不带的五个设备节点，并在 sandboxd 看到这棵树之前先做一次 chroot 自证：

```bash
sudo ./scripts/rootfs.sh --tag v2026.11.25          # -> /opt/flame/rootfs/v2026.11.25
sudo ./scripts/rootfs.sh --tag v2026.11.25 --check  # 校验已有的一份，不改任何东西
```

目录按 tag 分是故意的：一个镜像世代一份，否则 nsjail 会继续跑上一代的解释器，而镜像已经往前走，且没有任何东西
会报告这个差异。同样出于这个原因，脚本不会往非空目录里写——回退要用旧的树。

`rootfs.sh` 还会按所在宿主形态把根目录的属主/属组/模式钉死（§4.1）：setuid 生效的正规 Linux 上是 `root:root 0755`；
setuid 不生效的机器（WSL2 / `nosuid`）上是属组 `1000`（`flame` 用户的组）、模式 `0775`。后者是让非特权 nsjail 能以
uid 1000 在 rootfs 根目录下创建挂载点（`/workspace`、`/proc` 等）所必需的。升级后**不需要**再手动敲一遍
`chgrp 1000 && chmod 775`：每次 `--tag` 导出都会设好，`install.sh --check` 会校验，正式 `install.sh` 运行会自动修复
当前配置指向的目录。这类主机（setuid 不生效）上早于这个行为导出的目录可以一次性执行：

```bash
sudo chgrp 1000 /opt/flame/rootfs/<tag> && sudo chmod 775 /opt/flame/rootfs/<tag>
```

然后改主机策略文件。安装器只渲染过一次，之后不再碰它；`nsjail:` 块模板里已经填好，所以由**本版本**安装/渲染的主机上
只改一行：

```yaml
# /etc/flame/sandboxd.yaml
mode: nsjail                        # 原来是 docker

nsjail:
  binary: /usr/local/bin/nsjail     # 写绝对路径：unit 里的 PATH 是 systemd 的，不是你的
  rootfs: /opt/flame/rootfs/v2026.11.25
  uid: 99999
  gid: 99999
  disable_network: true
  read_only_rootfs: true            # 只读挂载；运行期什么都不修
  cgroup_version: auto
  # extra_args: ["-R", "/dev"]      # 只在无法 mknod 时用——见 4.3
```

```bash
sudo systemctl restart flame-sandboxd && ./scripts/health.sh
```

如果这台机器的 `/etc/flame/sandboxd.yaml` 是在本版本之前渲染的，就多一步：那份文件里没有 `nsjail:` 块（旧模板把它
注释掉了），只改 `mode:` 会在启动时报 `isolate: nsjail requires rootfs`。用
`install.sh --tag <tag> --registry … --force-config` 跑一次，让新模板重新渲染——而且要在 `/etc/flame/flame.env` 里的
`FLAME_TAG` 改成新 tag **之后**再跑，因为 `rootfs:` 是渲染时展开的 `${FLAME_TAG}`；顺序反过来，写进文件的就是上一代的
目录。`--force-config` 会重渲染全部五份配置，所以这些文件上其它的本地改动要自己补回去。

这里最容易错的三件事：

- **`--force-config` 会把 `mode: docker` 写回来。** 它会用 release 里的模板重渲染 `/etc/flame/sandboxd.yaml`，所以
  用过之后把 `mode:` 那行改回 `nsjail`（块本身模板里就有）。
- **这个模式下 `docker.image` 不再起作用。** 它的位置由 rootfs 顶替，所以节点运行时不需要沙箱镜像——但**导出那一刻**
  需要，这也正是路径里带 tag 的原因。
- **`network: on-request` 自己发不出网。** nsjail 断网靠 `clone_newnet` 加 `--iface_no_lo`；要放行 egress 必须在
  `extra_args` 里加 `--disable_clone_newnet`。`sandboxd` 只会记一条日志然后照常启动，所以你看到的现象是「egress
  请求拿不到网」，而不是启动失败。

### 4.3 无法 `mknod` 时

开发机上没有 root，或 Docker Desktop 的 overlay 拒绝该系统调用，rootfs 里就没有设备节点。这时在那一块里写
`extra_args: ["-R", "/dev"]`：它把宿主的 `/dev` 以只读方式绑进监狱，不需要 root 就能提供
`null` / `zero` / `random` / `urandom` / `tty`。生产机上能 `mknod` 就优先 `mknod`——绑定会把比它需要的更多的
设备交给监狱。

### 4.4 多机（tier 2 与 tier 3）

模式是每台机器的事，别处不记录：Consul 只带地址，网关既不知道也不关心某个节点用哪种隔离。所以池子里可以混用
docker 与 nsjail 节点——但那样 **镜像世代必须一致**，否则同一个请求落到不同节点会用不同的解释器作答。

每个 nsjail 执行器节点都要自己那份三件套：setuid 二进制、**同一个 tag** 导出的 rootfs、以及设备节点。release
包里既没有 `nsjail` 也没有 rootfs（§1），`install.sh` 只是把 `/opt/flame/rootfs` 建成空目录——这一步它留给你。

因此 §3.1 在新节点上多一步，位置在 `systemctl enable --now flame-sandboxd` 之前：

```bash
sudo ./scripts/rootfs.sh            # tag 与命名空间取自本节点的 /etc/flame/flame.env
```

把 `scripts/rootfs.sh` 与 `scripts/lib.sh` 跟二进制一起拷过去——脚本只要 bash 和 docker，而这个节点上既没有 release
目录也没有 compose 文件。本节点还没有 `flame/sandbox:<tag>` 的话它会自己拉。

其余都不变：拷过去的 `/etc/flame/sandboxd.yaml` 已经写着那个 tag，注册还是 `8500`，防火墙还是 `27081`。tier 3 对
这个模式没有任何改变——两个 tier 里 `sandboxd` 都裸跑，因为它就是持有特权的那一环；tier 3 拆开的是 nexus、
两个网关和数据面。

`/opt/flame/rootfs` 保持**机器本地**、一个世代一个目录。共享挂载并不被禁止——tag 目录本来就是同一个世代——但那样
每次执行都要从网络上读解释器；必须共享的只有 `/srv/flame/data`。

### 4.5 nsjail 节点怎么升级

`FLAME_TAG` 仍然是版本，但 rootfs **不跟着走**：`install.sh --tag …` 不碰 `/etc/flame/sandboxd.yaml`，于是节点会
继续跑上一世代的解释器，而且没有任何东西会报告这个差异。顺序是：先导出，再改指向。

```bash
# 1. 新世代，放进自己的目录（旧的留着，直到新的接过流量）
sudo ./scripts/rootfs.sh --tag v2026.11.26    # 本机还没有镜像的话它会先拉

# 2. 改指向，然后走 §5 的正常升级流程
sudo sed -i 's#^  rootfs: .*#  rootfs: /opt/flame/rootfs/v2026.11.26#' /etc/flame/sandboxd.yaml
sudo ./scripts/install.sh --tag v2026.11.26 --registry ghcr.io/<owner>/flame
sudo sed -i 's/^FLAME_TAG=.*/FLAME_TAG=v2026.11.26/' /etc/flame/flame.env
flame up -d && sudo systemctl restart flame-sandboxd
```

`rootfs.sh --tag <new>` 会把新目录的根属组/模式按当前宿主自动设好（§4.2），所以权限这一步不必每个世代手工重复；
`install.sh --check` 会报出不对的目录，正式 `install.sh` 运行会自动修复当前配置指向的树——覆盖旧脚本导出的目录或从
别的机器拷来的目录。

回滚就是把 `rootfs:` 指回上一个目录再重启——这也是旧目录要留到新世代接过流量之后的原因。删掉它，回滚就变成重建。

### 4.6 nsjail 节点出问题时

| 现象 | 原因 |
|---|---|
| 启动时报 `isolate: nsjail binary not found ("nsjail")` | 不在 unit 的 `PATH` 里；`nsjail.binary` 写绝对路径 |
| `isolate: nsjail requires rootfs` | `nsjail.rootfs` 为空——rootfs 目录本身从不做存在性检查，写错路径要到更晚才失败 |
| `codehost: start python3: open /dev/null: no such file or directory` | 缺设备节点——见 4.2，或用 `-R /dev`——见 4.3 |
| 语言被报成 unavailable，nsjail 退出码 `255` | rootfs 里的解释器路径不对，或 `/usr/local/bin/lua` 在而它的 `/usr/bin/lua5.4` 目标没了 |
| 节点注册成功，但每次执行都 `EPERM` / `ENOSYS` | cgroup v1、内核没有 user namespace，或 nsjail 丢了 setuid 位：看 `stat -fc %T /sys/fs/cgroup` 与 `stat -c %a /usr/local/bin/nsjail`，再手工跑 `nsjail -Mo -q -R / -- /bin/true`（nsjail 没有 `--version`） |
| WSL2 / `nosuid` 宿主上挂载 `/workspace` 时报 `mkdir(...): Permission denied` | rootfs 根目录不是组 `1000` 模式 `0775`——非特权 nsjail 以 uid 1000 在根下创建挂载点（4.2：`rootfs.sh` 会设置、`--check` 会校验；已有目录执行 `sudo chgrp 1000 <rootfs> && sudo chmod 775 <rootfs>`） |
| `network: on-request` 下 egress 请求拿不到网 | `extra_args` 里缺 `--disable_clone_newnet`（4.2） |

## 5. 升级与回滚

`FLAME_TAG` **就是**版本：它决定镜像 tag、release 目录和 `flame.env` 里的那一行。

```bash
# 升级：先放新 tag，再改那一行
sudo ./scripts/install.sh --tag v2026.11.26 --registry ghcr.io/<owner>/flame
sudo sed -i 's/^FLAME_TAG=.*/FLAME_TAG=v2026.11.26/' /etc/flame/flame.env
flame up -d && systemctl restart flame-sandboxd flame-browserd

# 回滚：把旧 tag 写回去，重复同样的两条命令
```

`install.sh` 从不覆盖 `/etc/flame/flame.env`、各服务配置和 `/srv/flame/data`——它们装的是主机策略、密钥和
租户数据。`--force-config` 只用新 release 的模板重渲染配置（别的都不动）。

`mode: nsjail` 的升级多一步，而且没人替你把关：rootfs 不在 release 里，所以重启之前要先导出新世代并把
`rootfs:` 改过去（§4.5）。

## 6. 出问题了

| 现象 | 原因 |
|---|---|
| nexus 反复重启，日志说读不到配置 | `/etc/flame/nexus.yaml` 不存在——bind mount 在源文件缺失时会创建同名目录（见 2.2） |
| `pull access denied` / `unauthorized` | 拉的不是 `ghcr.io/<owner>/flame/*`，或网络挡住了 GHCR |
| 容器起来就退出 | 缺上游镜像（consul / postgres / redis / litellm）；`install.sh` 结尾会点名是哪个 |
| 写租户文件 `permission denied` | `/srv/flame/data` 不是 uid 1000，或两台机器指向了不同路径 |
| `health.sh` 报沙箱不可用 | `flame-sandboxd` 没启动，或网关到不了 `27081` |
| `exec format error` | 主机是 arm64 而镜像是 amd64；在目标架构上重跑 `install.sh --check` |
| nsjail 节点注册成功但什么都跑不了 | §4.6——通常是三件：二进制不在 `PATH`、rootfs 缺 `/dev` 节点、rootfs 是上一世代 |
| 浏览器工具返回 `browser disabled: no instance reported a usable browser` | 宿主 `PATH` 上没有浏览器；`/opt/flame/current/bin/browserhost --selftest` 会指出，`health.sh` 打印同一行。装 Chromium 或 Google Chrome，然后 `systemctl restart flame-browserd` |

## 7. 本文不覆盖

- **模型配置。** seed 给租户 `t0` 一个 `DeepSeek` 供应商、key 为空；在控制台填入真实 key 并通过 LiteLLM 上线
  对应模型之前，什么都不会回答。
- **租户 schema 升级。** 平台 SQL 幂等且按固定顺序执行；租户 schema 完全不做迁移（`deployment.zh.md` §11）。
- **TLS 证书。** 放进 `/etc/flame/tls/`；只有当 `fullchain.pem` 与 `privkey.pem` 同时存在，nginx 才会挂上 TLS
  的 server 块。
- **备份。** `/srv/flame/data` 加 PostgreSQL 卷，再加 `/etc/flame/flame.env`（没有它，加密过的值读不回来）。
- **浏览器。** `browserd` 驱动的是宿主 `PATH` 上已有的 Chromium 或 Google Chrome，安装器两个都不装。没有浏览器
  时服务照常启动、注册、`/healthz` 返回 200——只有浏览器工具不可用，所以 `health.sh` 单独有一行 `browser`。
