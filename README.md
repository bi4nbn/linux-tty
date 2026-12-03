# linux-tty

**SSCLOUD Linux-TTY Console** —— 无显示器 Linux 设备的物理控制台菜单。单文件 Go 静态二进制，开机跑在物理 `tty1` 上，无需登录即可按键配置网络、Ping、查看磁盘、重启/关机。

支持 RHEL/CentOS/Rocky/Alma 与 Debian/Ubuntu。

![linux-tty menu](docs/menu.png)

## 菜单

| 按键 | 功能 |
|------|------|
| 1 | 静态 IP（自动备份原配置；bond 主接口可直接改 IP，保留 bond/slave/MAC/IPv6） |
| 2 | DHCP（bond 主接口可直接改 DHCP，保留 bond/slave/MAC/IPv6） |
| 3 | bond/链路聚合（默认接口名 eth0；可选 1 块网卡的单网卡模式，或多网卡 bond；静态/DHCP，可指定 MAC/接口名） |
| 4 | Ping 测试：IPv4 固定 2 包；检测到 IPv6 时再对 IPv6 目标测 2 包 |
| 5 | 磁盘列表（整盘，系统盘标 `[SYS]`） |
| 6 | 重启 |
| 7 | 关机 |
| 8 | 进入系统（agetty 账号密码登录，退出自动回菜单） |
| 9 | 在线更新（优先 curl，其次 wget；需要网络） |
| `666` | 隐藏：免密进入 root shell（菜单不显示） |
| `p1` | 隐藏：全屏硬件总览（服务器型号/SN、CPU、内存插槽、RAID、磁盘、网卡），Ctrl+C 返回；服务器 SN 直接读 DMI（无需 ipmitool），内存插槽优先 `dmidecode`，缺失时解析 SMBIOS Type 17；DIMM 使用 SMBIOS 原始 `Locator` 显示“槽位-容量”（如 `PROC 1 DIMM 1-16G`），与服务器/BIOS 槽位名对应，每行显示 2 条；RAID 控制器型号优先读 `Product Name`，过滤 `Model=0`/`N/A` 等伪值；没有有效 storcli/perccli 型号时再从逻辑卷磁盘型号（如 `PERC_H730P_Mini`）反推，避免 Dell PERC H730 被 lspci 显示成 LSI 芯片型号 `3108`；HP 服务器会回退到 `ssacli` 识别 Smart Array；磁盘只列整盘并过滤分区，NVMe 多路径按序列号去重 |

网卡状态列表在 `link=up` 后显示协商速率（bond 主口按活动成员计算实际聚合速率（LACP 对 up 成员求和，active-backup 取当前 active slave），成员口显示各自速率）。任意输入框按 `Ctrl+C` / `ESC` 回主菜单。

修改网络配置前会备份到 `/var/backups/netcfg`；如果新配置应用失败，会自动恢复并重新应用旧配置。RHEL 的 ifcfg 重写会保留 `UUID`、`HWADDR`、`MTU`、`ETHTOOL_OPTS` 等非网络地址字段。

菜单 5 同时支持 LSI MegaRAID / Dell PERC（`perccli`/`storcli`）和 **HP Smart Array**（`ssacli`/`hpssacli`/`hpacucli`）。SLOT 列会带上 RAID 模式：单盘逻辑卷显示 `RAID0:12`，多盘阵列父行显示 `RAID5`、子行显示槽位号。Dell PERC 的槽位来自 `EID:Slot`，显示时只取 Slot；HP 逻辑卷通过 `ssacli ctrl all show config detail` 映射回物理盘位。磁盘页按终端高度自动分页填满屏幕：BIOS 25 行时每页 18 行数据，UEFI 48 行时每页 41 行；按 Enter 翻页、输入 `q` 退出。表格按终端实际列数自适应：容量 ≥1T 用 T、<1T 用 G 显示；PERC/SR130 的物理盘容量从 `Raw size` 的扇区数重新计算，不使用阵列卡取整后的显示值。80 列时保持最小六列布局（DEVICE/SIZE/TYPE/SLOT/HEALTH/SERIAL），更宽的 UEFI 控制台会把六列按比例铺满整行，表头和宽屏内容居中；超长字段用 `...` 截断。SERIAL 列显示“品牌-序列号”（如 `INTEL-PHYS...`、`HGST-VKK...`），品牌从阵列卡/udev 的 Model 推断；NVMe 再用 PCI vendor ID 兜底（如 `0x1c5f` → MEMBLAZE、`0x1b96` → WD），识别不到时只显示序列号。没有阵列卡时，`ID_BUS=scsi` 的直连盘再用 `smartctl -i` 区分 SATA / SAS，避免把 SAS HBA 后面的 SATA 盘误标成 SAS。SR130/SAS3008 这类控制器在未配置 VD 时会把物理盘以 `UGood / DG=-` 暴露给 OS；菜单会从 `storcli64` 读取其 EID:Slot、SATA/SAS、SSD/HDD 和序列号，不再回退到系统默认值。HEALTH 由阵列卡工具计算：PERC 读取 `State`、介质/其他错误、预测故障和 SMART，HP 读取物理盘与逻辑盘 `Status`；NVMe 在安装 `smartctl` 时显示**剩余寿命百分比**（100% - `Percentage Used`），失败显示 `BAD`；直通盘用 `smartctl -H` 显示 `OK`/`BAD`。正常 `OK`、预警 `WARN`、故障 `BAD`，无健康数据源的盘显示 `-`。逻辑卷对应多块物理盘时，父行显示 RAID 模式，下面用树形列出每个物理盘位和序列号。NVMe 盘优先通过 SMBIOS 显示 PCIe 插槽名（如 `Slot 2`），没有映射时回退到 PCI 地址。

### Bond / 链路聚合

菜单 3 用于配置 bond，默认接口名就是 `eth0`（也可以改成其它空闲接口名）；只选 1 块网卡时进入单网卡模式，会创建单 slave bond，保留 MAC/名称能力但没有冗余：

- 至少选择 2 块物理网卡；自动过滤 `lo`、`docker`、`veth`、`br-` 等虚拟接口
- 支持 `802.3ad` LACP、`active-backup`、`balance-rr`
- 支持静态 IPv4 / DHCP
- bond 默认命名为 `eth0`，选中的成员网卡先按接口名排序，再持久改名为 `eth1`、`eth2`、`eth3`……，避免输入 `6 5` 这种顺序造成 `eth1/eth2` 名字互换死锁
- 目标 bond 名或 `eth1..ethN` 已被其它物理接口占用时，会自动把占用接口改名为 `<名称>old` 再继续，不阻塞重复组 bond；如果占用者是另一个 bond master，则明确报错，避免误删其它聚合
- 菜单 1/2 的接口列表中，bond 主接口会带 `[BOND]` 标记
- 菜单 3 只列物理网卡；bond 主口和虚拟接口不显示，已有 bond 成员物理口仍显示，方便重新组 bond
- bond 配置固定走手动流程：MAC、模式、IPv4、IPv6 分别询问；DNS 固定使用 `223.5.5.5` / `223.6.6.6`，不再询问
- IPv4 配置完成后，会单独询问是否配置 IPv6；可填 IPv6 地址/网关，也可以跳过
- 跳过 IPv6 时会保留接口原有的 IPv6 配置，不会因为重写 bond 而丢掉
- 可指定 bond 的 MAC 地址；留空则沿用硬件 MAC
- 接口名可改为 `eth0`；如果 `eth0` 已被物理网卡占用，会提示把该物理口改名为 `eth0old`（或 `<名称>old`），并把它作为 bond 的 slave，同时写 systemd `.link` / udev 规则持久化改名，重启后仍保持 `eth0` 为 bond、原物理口为 `eth0old`
- 如果安装系统时用 kickstart/udev 把某块网卡固定命名成 `eth0`，工具会把旧规则里的 `NAME="eth0"` 一并改成 `eth0old`，避免重启后物理口抢回 `eth0`
- 启动时会清理同一 MAC 下旧的 `systemd .link` 文件（例如残留的 `10-eth0.link`），只保留当前 bond 对应的 `10-linux-tty-<名称>.link`，避免两个 `.link` 在重启时抢命名
- CentOS 7 写入 `/etc/sysconfig/network-scripts/ifcfg-*`，NetworkManager 与 network-scripts 两种模式都兼容；`BONDING_OPTS` 使用内核数字模式（`0`/`1`/`4`），避免 `mode=802.3ad` 字符串导致 bond 不起来
- Debian 12 写入 `/etc/network/interfaces`，使用 `bond-master`/`bond-slaves`/`bond-mode`；自动识别 `ifenslave` 的 ifupdown hook
- Debian 应用 bond 时用 `ip link` / `ip addr` / `ip route` 直接重建 bond、挂成员、配 IPv4/IPv6；静态地址不再重启 networking。DHCP 优先调用 `dhclient`/`udhcpc`，两者都不存在时才回退 networking 重启
- 写入前备份到 `/var/backups/netcfg/bond.<时间>`；应用失败自动恢复旧配置
- 预配置优先：即使所有成员网卡都没插网线/全部 down，也保留 bond 配置，不回滚；链路恢复后自动生效
- 有部分成员 up 时提示 `degraded, config kept`；全部成员 down 时提示 `no member link is up; bond configuration is kept`
- 只有配置写入/改名本身失败才回滚，链路状态不再触发回滚
- `802.3ad` 仍会等待 LACP 协商（最多 45 秒）；降级状态也会保留配置
- 应用后会显示 bond 状态、当前活动 slave、IP 和 MAC

### 手动槽位映射

部分服务器的 SMBIOS 不提供 NVMe 物理槽位（DMI 中为 `0000:ff:1f.7` 占位符）。二进制已内置 Dell R730xd 的 Slot 6 拆分规则：`05:00.0` / `06:00.0` 分别显示 `Slot 6-1` / `Slot 6-2`，不再需要额外配置文件。其他机型仍可创建可选文件 `/etc/linux-tty.slots` 覆盖 SLOT 列，键可以是 PCI BDF、设备名或磁盘序列号，值取该行剩余文本：

```text
05:00.0          Slot 6-1
06:00.0          Slot 6-2
nvme0n1          Slot 6-1
S438NA0N910155   Slot 6-1
```

菜单会优先使用该映射；没有配置的盘继续走 SMBIOS/PCI 地址自动映射。修改后重启 `linux-tty@tty1` 生效。

## 快速安装

```bash
curl -fsSL https://bash.niteng.net/iso/tty.sh | bash
```

自动完成：下载二进制、安装 systemd unit、关闭 sysrq。装完即跑在 tty1。

已安装的机器可以跑同一条命令更新，也可以直接在控制台菜单按 `9` 更新。

安装脚本支持两个环境变量：

- `LINUX_TTY_TARGET=tty1`：安装/重启哪个 tty 实例（默认 `tty1`）
- `LINUX_TTY_NO_RESTART=1`：只安装二进制，不重启服务（菜单 9 使用，由菜单自己重启当前 tty）

## 手动部署

```bash
# 1. 二进制
install -m 0700 linux-tty /usr/local/sbin/linux-tty

# 2. systemd unit
cat > /etc/systemd/system/linux-tty@.service <<'EOF'
[Unit]
Description=SSCLOUD Linux-TTY Console
After=systemd-user-sessions.service plymouth-quit-wait.service
Before=getty.target
Conflicts=getty@%i.service linux-root@%i.service

[Service]
Environment=LANG=en_US.UTF-8
ExecStart=/usr/local/sbin/linux-tty
Restart=always
RestartSec=0
StandardInput=tty
StandardOutput=tty
StandardError=tty
TTYPath=/dev/%I
KillMode=process

[Install]
WantedBy=multi-user.target
EOF

# 3. 666 root-shell 脚本（不需要可删）
cat > /usr/local/sbin/linux-root-shell <<'EOF'
#!/bin/bash
/bin/bash -l
exec /usr/local/sbin/linux-tty
EOF
chmod 700 /usr/local/sbin/linux-root-shell

# 4. 关闭 sysrq
echo 'kernel.sysrq = 0' > /etc/sysctl.d/99-linux-tty.conf
sysctl -w kernel.sysrq=0

# 5. 启用
systemctl daemon-reload
systemctl enable --now linux-tty@tty1.service
```

## 每日自动更新

程序内置每天本地时间 **01:00** 自动执行一次更新，等同于自动按一次菜单 `9`：

1. 下载并执行最新 `tty.sh`
2. `tty.sh` 安装新二进制并做启动自检
3. 安装成功后重启当前 tty 的 `linux-tty@<tty>.service`
4. 下载/安装失败时保留当前服务

状态文件：

```text
/var/lib/linux-tty/last-auto-update
```

日志：

```text
/var/log/linux-tty-auto-update.log
```

同一天只执行一次；更新后服务重启，新进程看到当天状态不会再重复更新。更新前会执行 `linux-tty --version` 对比，版本相同则直接跳过安装和重启。

禁用内置自动更新：

```bash
systemctl edit linux-tty@tty1.service
# [Service]
# Environment=LINUX_TTY_AUTO_UPDATE=0
```

不依赖外部 `systemd timer`。

更新地址优先使用 `https://bash.niteng.net/iso/tty.sh`；如果主站 404/不可用，会自动回退到 GitHub Raw：

```text
https://raw.githubusercontent.com/bi4nbn/linux-tty/main/tty.sh
https://raw.githubusercontent.com/bi4nbn/linux-tty/main/src/linux-tty
```

## 网络后端

启动时读 `/etc/os-release` 自动探测发行版：

- **RHEL 系**（CentOS/RHEL/Rocky/Alma/Fedora）：写 `/etc/sysconfig/network-scripts/ifcfg-*`，`nmcli` 生效。
- **Debian 系**（Debian/Ubuntu/Kali）：netplan 或 `/etc/network/interfaces`，自动识别；netplan 会保留原有的 `renderer`（networkd/NetworkManager）。

bond/bridge/VLAN/team/OVS 主接口或其成员接口会被拒绝修改，避免破坏堆叠网络配置。bond 主接口（`/sys/class/net/<nic>/bonding`）的 IP 会显示在菜单顶部。

## 编译

```bash
# Windows（自动递增 patch，2.0.9 -> 2.1.0，并写 VERSION）
.\build.ps1

# Linux/macOS（手动指定版本号）
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w -X main.version=v2.0.0" -o linux-tty .
```

静态链接、无第三方 Go 依赖，x86_64，约 2.5 MB。运行时仍会调用系统自带的 `ip`、`nmcli`/`ifupdown`/`netplan`、`udevadm`、`lscpu`、`ping`、`agetty` 等命令；最小化系统如果缺少这些工具，对应功能会降级或报错。

版本规则：从 `2.0.0` 起，patch 为 `0..9`，到 `10` 进位到 minor（`2.0.9 -> 2.1.0`）。`build.ps1` 自动递增；Linux 构建命令需要手动传入。

单元测试：

```bash
cd src && go test ./...
```

## 安全

- 二进制 `0700 root:root`，必须 root 运行。
- `666` 是隐藏免密 root 入口，物理 VT 和串口控制台（`tty1`/`ttyS0`/`ttyUSB0`/`ttyAMA0`）可用，**仅在物理/带外访问受控的设备上启用**；SSH 的 `pts/N` 不开放，输入 `666` 会立即提示当前控制台并返回菜单。菜单 8（Exit and enter the system）同样只允许物理/串口控制台，SSH 下会立即报错而不会去 `tty1` 执行 agetty。不需要时删掉 `/usr/local/sbin/linux-root-shell` 即可关闭。
- 菜单 9 会以 root 执行从 `bash.niteng.net` 下载的安装脚本；无法访问该地址的环境请改用 U 盘/离线安装。
- 安装脚本会保留上一版二进制为 `/usr/local/sbin/linux-tty.bak`，新版本启动失败时可用于回滚。

## 卸载

```bash
systemctl disable --now linux-tty@tty1.service
rm -f /etc/systemd/system/linux-tty@.service
rm -f /usr/local/sbin/linux-root-shell
rm -f /usr/local/sbin/linux-tty /usr/local/sbin/linux-tty.bak
rm -f /etc/sysctl.d/99-linux-tty.conf
rm -f /etc/netplan/99-linux-tty.yaml
systemctl daemon-reload
```

网络配置文件不会自动还原，需要时从 `/var/backups/netcfg` 手动恢复。
