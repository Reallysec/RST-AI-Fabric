# RST AI Fabric 部署与运维手册

适用版本：1.0。面向客户运维人员。

## 1. 环境要求

| 项 | 要求 |
|---|---|
| 网关服务器 | Linux x86_64 或 ARM64（麒麟、统信、CentOS、Ubuntu 均可），2 核 4GB 起，磁盘 50GB 起（调用日志默认保留 90 天） |
| 软件 | Docker 20.10+ 与 docker compose 插件 |
| 推理服务器 | 已部署 vLLM（OpenAI 兼容服务，`vllm serve ...`），网关能访问其端口 |
| 机器标识 | `/etc/machine-id` 存在且非空（License 绑定本机）。缺失时执行 `systemd-machine-id-setup` |

网关本身不需要 GPU。网关与推理服务器可以是同一台机器。

## 2. 安装（离线）

```bash
tar xzf rst-ai-fabric-1.0.0-linux-amd64.tar.gz     # ARM 服务器用 arm64 包
cd rst-ai-fabric-1.0.0-linux-amd64
./install.sh
```

安装脚本会导入镜像、生成随机数据库密码（写入 `.env`）并启动服务。查看初始管理员密码：

```bash
docker compose logs rst-ai-fabric | grep password
```

浏览器访问 `http://<服务器IP>:8080`，用户名 `admin`。**首次登录后立即修改密码，并在“设置 → 个人”开启双因素认证。**

## 3. 激活 License（企业版功能）

不激活也能使用全部社区版功能，可以跳过本节。激活后解锁企业版功能。

控制台 → License：

- **能访问互联网**：粘贴授权方提供的 License Token，点击激活。之后每天自动联络授权服务器一次；断网 3 天内不影响使用。
- **内网隔离**：填写客户标识，点击“下载指纹请求”，把文件发给授权方；收到 `.lic` 文件后上传激活。离线授权无需联网。

License 过期或失效后，企业版功能停用，设置会保留；模型调用和社区版功能不受影响：

- **LDAP / AD、飞书登录**：普通账号不能登录，来自目录或飞书的管理员仍能登录；本地账号不受影响
- **主备**：主用网关故障后备用网关不会自动接管，停止、重启和控制台切换仍可用，见 13.5
- **预付费项目**：余额用完后不再拒绝调用，用量照常扣减
- **提示词注入检测、外部审核**：已启用的规则继续生效，但只能停用
- **日志转发**：暂停，恢复授权后从中断处继续
- **自定义产品名和 Logo**：恢复为默认

## 4. 接入推理服务器

### 4.1 启动 vLLM（推荐参数）

```bash
vllm serve Qwen/Qwen2.5-72B-Instruct \
  --served-model-name qwen2.5-72b \
  --host 0.0.0.0 --port 8000 \
  --api-key <内部密钥，可选> \
  --scheduling-policy priority      # 可选：让网关的 Key 优先级在 vLLM 内部生效
```

**投机解码（可选，提速不降质）**：模型自带 MTP 层时（如 Qwen3-Next、DeepSeek-V3/R1 系列），加上

```bash
  --speculative-config '{"method": "mtp", "num_speculative_tokens": 2}'
```

模型先草拟 2 个 token，再一次前向校验，输出与不开启时一致，单请求生成速度通常明显提升。`num_speculative_tokens` 建议 2–3，过大反而变慢，长上下文下也更易出错。
较旧的 vLLM 版本需按模型写方法名（Qwen3-Next 为 `qwen3_next_mtp`），以所用版本的文档为准。高并发、GPU 已跑满时收益会变小，开启前后可在模型页对比吞吐。
没有 MTP 层的模型，在代码编辑、长文改写这类输出大量重复输入的场景，可以用 `'{"method": "ngram", "num_speculative_tokens": 4, "prompt_lookup_max": 4}'` 从上下文里草拟。

### 4.2 在控制台添加模型

控制台 → 模型 → 添加模型：

- **对外名称**：客户端请求里的 `model`，例如 `qwen2.5-72b`
- **上游**：每台 vLLM 一行，地址形如 `http://10.0.0.5:8000/v1`，模型名填 `--served-model-name`。多台服务器部署同一模型时添加多行，网关自动负载均衡、故障切换
- **并发上限**：该模型所有上游合计同时处理的请求数，满了按 Key 优先级排队（默认最多等 30 秒）。建议设为各 vLLM `--max-num-seqs` 之和
- **别名**：例如 `gpt-4o-mini`，让现有应用无需改代码
- **降级模型**：本模型满载或故障时自动改用的备用模型
- **拒绝图片和视频**：多模态请求可以只给图片地址，由 vLLM 自己去下载，调用方因此能让 GPU 服务器访问内网地址。不需要图片的模型请打开“拒绝图片和视频”；需要图片的，用 vLLM 的 `--allowed-media-domains` 限定可访问的域名，或用防火墙限制 GPU 服务器的出站访问
- **优先级调度**：仅当 vLLM 以 `--scheduling-policy priority` 启动时开启
- **响应缓存**：默认关闭。“完全相同”适合反复问同样问题的应用（知识库问答、批量分类、向量化）；“问法相近”另外放过“怎么/如何”、客套话、句末标点这类差别，只比较文字，不调用模型，命中不多；翻译、纠错等处理文字本身的应用不要用。缓存在网关内存里，最多占 256 MB，重启后清空；同一项目内的 Key 共用。规则见 API 文档“响应缓存”

保存后点“测试连接”，逐台确认可达。网关会自动读取各 vLLM 的 `/metrics`（运行中/排队请求数、KV Cache 占用），优先把请求发往最空闲的节点；相同系统提示词的请求会尽量落在同一台以复用 vLLM 前缀缓存。模型页可看到每台的实时负载。

### 4.3 GPU 节点监控（可选）

1. 控制台 → GPU 节点 → 添加节点，记下生成的节点令牌（只显示一次）
2. 在 GPU 服务器上安装安装包 `agent/` 目录中的程序：

```bash
install -m 755 agent/rst-ai-fabric-agent /usr/local/bin/
cp agent/rst-ai-fabric-agent.service /etc/systemd/system/
install -m 600 /dev/null /etc/rst-ai-fabric-agent.env   # 只有 root 能读；service 文件所有人可读，不要把令牌写在里面
cat > /etc/rst-ai-fabric-agent.env <<'EOF'
RST_FABRIC_SERVER=https://ai.example.com
RST_FABRIC_NODE_TOKEN=fnd_...
EOF
systemctl daemon-reload && systemctl enable --now rst-ai-fabric-agent
```

Agent 每 15 秒上报 GPU 利用率、显存、温度、功耗和主机内存/负载。NVIDIA GPU 需要已安装驱动（`nvidia-smi` 可用）；AMD GPU（预览）需要已加载 amdgpu 驱动，agent 直接读取驱动的 sysfs 信息，不依赖 ROCm 工具。
排查：`RST_FABRIC_SERVER=x RST_FABRIC_NODE_TOKEN=y rst-ai-fabric-agent -once` 打印一次采集结果。
令牌泄露或更换人员时，在节点卡片的“…”菜单中重新生成令牌，旧令牌立即失效。早期版本的 service 文件把令牌写在 `Environment=` 中，本机用户都能读到，建议改成上面的写法并重新生成令牌。
网关升级后 agent 会从网关自动升级（第 10.2 节）；service 文件中的 `StateDirectory=rst-ai-fabric-agent` 不要删除。

### 4.4 从控制台远程部署模型（可选）

在 GPU 服务器上为 agent 额外设置以下环境变量并重启（需要已安装 Docker，agent 运行用户能执行 `docker`；NVIDIA GPU 还需要 NVIDIA Container Toolkit）：

```
RST_FABRIC_AGENT_MANAGE=1
RST_FABRIC_ALLOWED_IMAGES=vllm/vllm-openai,lmsysorg/sglang   # 允许运行的镜像，逗号分隔；不设时允许下表的官方镜像
RST_FABRIC_HF_CACHE=/data/hf-cache                  # 模型下载缓存目录
RST_FABRIC_MODEL_DIR=/data/models                   # 可选：本地模型目录，容器内为 /models（只读）
RST_FABRIC_ADVERTISE_HOST=10.0.0.5                   # 网关访问这台服务器用的 IP
```

之后在控制台 → GPU 节点 → 部署：选择节点、推理引擎、模型（HuggingFace 仓库名或 /models/... 路径）和 GPU，保存即启动。镜像、端口和引擎参数在高级选项中；
运行中后点“登记为模型上游”即可对外提供。内网无法访问 HuggingFace 时，在环境变量中加 `HF_ENDPOINT=https://hf-mirror.com`，或把模型放到 `RST_FABRIC_MODEL_DIR`。
安全说明：agent 只运行允许列表中的镜像，控制台填写的参数只传给推理引擎，无法添加 Docker 参数（如特权模式、挂载宿主机目录）。

**推理引擎**

| 引擎 | 官方镜像 | 说明 |
|---|---|---|
| vLLM | `vllm/vllm-openai`；AMD GPU 用 `vllm/vllm-openai-rocm` | 默认 |
| SGLang | `lmsysorg/sglang` | 密钥只能用启动参数传入，本机用户可在进程列表中看到 |
| TensorRT-LLM | `nvcr.io/nvidia/tensorrt-llm/release` | **推理接口不校验密钥**，能访问该端口的机器都可以直接调用，请用防火墙只放行网关 |
| 自定义 | 自行填写 | 节点上须另设 `RST_FABRIC_ALLOW_CUSTOM_ENGINE=1`。命令可用 `{model}`、`{name}`、`{port}`（容器内端口 8000）、`{key}` 占位；就绪检查默认访问 `/health` |

- 除 vLLM 外的引擎需要 Agent 与网关同版本。旧版 Agent 的节点上只能选 vLLM；Agent 降级后，这些部署会显示出错，但容器不会被改动
- 自定义引擎可以在允许的镜像里运行任意命令，只在信任控制台管理员的节点上开启
- 不开启自定义引擎也不等于隔离：部署的启动参数和环境变量由控制台管理员填写，`--trust-remote-code` 等参数会执行模型仓库里的代码，容器与主机共享 IPC。能部署模型的管理员应视为能在该节点的容器中运行代码
- 节点首次连接后才开启远程管理，或网关访问它的地址变了（改了 `RST_FABRIC_ADVERTISE_HOST`，或没有设置它而服务器换了 IP）时，需要管理员在节点详情页点“允许”才生效。这样即使节点令牌泄露，也不能让网关把模型和请求交给别的机器
- 自动伸缩读取引擎的排队指标。SGLang 已自动开启指标；自定义引擎没有 vLLM、SGLang 或 TensorRT-LLM 格式的指标时，只能按网关看到的请求数判断
- 换引擎会清空原来的额外参数，因为各引擎的参数名不同

**LoRA 适配器（vLLM）**

一个部署可以在同一份基础模型上同时提供多个微调版本，比每个版本单独部署省显存。在高级选项的“LoRA 适配器”中每行填一个 `名称=路径`，路径是 HuggingFace 仓库名或节点上的 `/models/...`。运行后点“登记为模型上游”，选择适配器，它就成为一个独立的模型，可单独设置权限、限流和价格。

- 增减适配器会重建容器。正被某个模型使用的适配器不能移除，请先在该模型中删除对应上游；改名时上游会自动跟着改
- 默认支持的最大秩为 64，最多 4 个适配器同时在显存里参与计算，其余的用到时换入。可在额外参数中用 `--max-lora-rank`、`--max-loras` 调整，调大会占用更多显存
- 登记到多个模型的部署不会被自动伸缩启停
- 需要 Agent 与网关同版本

**NVIDIA MIG 切片**

A100、H100 等支持 MIG 的 GPU 开启 MIG 并创建切片后（在节点上用 `nvidia-smi mig` 操作），部署表单的 GPU 列表会在这张卡下列出切片，如 `#0:1 MIG 3g.20gb`，一个部署可以只用一个切片。

- 开启了 MIG 的 GPU 不能整卡选择，只能选它的切片；显存估算按切片大小计算
- 切片编号 `0:1` 表示 0 号 GPU 的 1 号切片。在节点上删除并重建切片后编号可能变化，相关部署需要重新选择
- 一个切片只适合单卡能放下的模型，多个切片之间不能做张量并行
- 需要 Agent 与网关同版本；旧版 Agent 不上报切片

**AMD GPU（预览）**

装有 amdgpu 驱动的服务器会显示 AMD GPU 的型号、显存、利用率、温度和功耗，节点详情显示 ROCm 版本（读取 `/opt/rocm/.info/version`）。远程部署时 agent 只把所选 GPU 交给容器（`/dev/kfd` 和对应的 `/dev/dri/renderD*`），vLLM 默认使用 `vllm/vllm-openai-rocm` 镜像。

- 不提供 TensorRT-LLM；SGLang 需要在高级选项中改用带 `rocm` 的镜像标签
- 同一台服务器上同时有 NVIDIA 和 AMD GPU 时只管理 NVIDIA GPU
- 尚未在 AMD 真机上验证

**工具调用（vLLM、SGLang）**

引擎要知道模型用哪种格式输出工具调用，否则带 `tools` 的请求会失败（vLLM 返回 400）。从“常用模型”里选的模型会自动填好；手动填写模型时，在高级选项的“工具调用格式”中选择，例如 Qwen2.5、Qwen3 选 `hermes`，Qwen3.5 及以后和 Qwen3-Coder 选 `qwen3_xml`（SGLang 分别是 `qwen` 和 `qwen3_coder`）。升级前创建的部署不会自动改，需要编辑后重新启动。

**KV 缓存扩展到内存（vLLM、SGLang）**

长上下文或并发高时，显存放不下的 KV 缓存可以放到主机内存，命中时不用重新计算。在高级选项的“KV 缓存扩展到内存”中填写大小（GiB），会自动写入启动参数：vLLM 为 `--kv-offloading-size`，SGLang 为 `--enable-hierarchical-cache --hicache-size`。

- 需要较新版本的引擎镜像；镜像不认识这些参数时容器会启动失败，日志里能看到原因
- 占用的是主机内存，vLLM 最多填主机内存的一半：它放在 `/dev/shm`，默认只有内存的一半，超出时引擎可能启动失败
- 修改会重建容器

**投机解码（vLLM、SGLang）**

高级选项的“投机解码”先猜出后面几个 token 再一次验证，能降低逐 token 延迟，输出内容不变。选择后会自动写入启动参数：

| 选项 | vLLM | SGLang | 适用 |
|---|---|---|---|
| N-gram | `--speculative-config '{"method":"ngram",...}'` | `--speculative-algorithm NGRAM` | 不需要额外模型；输出大量复述输入时（摘要、改写、代码修改）效果好。只适合低并发：A100 40GB 上用 Qwen2.5-3B 实测，单路快约 11%，64 路并发时总吞吐从 4377 降到 2455 tok/s |
| EAGLE3 | `{"method":"eagle3","model":"<草稿模型>",...}` | `--speculative-algorithm EAGLE3 --speculative-draft-model-path <草稿模型>` | 需要为该模型训练的 EAGLE3 草稿模型 |
| MTP | `{"method":"mtp","num_speculative_tokens":1}` | `--speculative-algorithm EAGLE` | 模型自带 MTP 层时（如 DeepSeek-V3、Qwen3-Next、MiMo） |

- 手工写的投机参数显示为“自定义”，不会被改动；模型目录里自带的 MTP 配置显示为 MTP
- 高并发时投机解码可能降低总吞吐，上线前用压测对比
- 修改会重建容器

**性能取向（vLLM）**

“低延迟”写入 `--max-num-batched-tokens 2048`，预填充分成小块，逐 token 延迟更稳；“高吞吐”写入 `--max-num-batched-tokens 16384`，吞吐和首 token 时间更好（vLLM 调优文档的建议）。“默认”去掉该参数，手工填的其他值显示为“自定义”。

**引擎版本**

镜像输入框的候选列表包括节点允许的镜像和模型目录推荐的引擎版本（按节点的 GPU 厂商筛选）。推荐版本随模型目录在线更新，不需要升级网关。

**模型来源：ModelScope**

vLLM 和 SGLang 部署可以把“模型来源”从 HuggingFace 改为 ModelScope，国内不用镜像站也能下载。模型名填 ModelScope 上的名字，常见模型（如 `Qwen/Qwen2.5-7B-Instruct`）两边同名。选择后会自动写入环境变量 `VLLM_USE_MODELSCOPE=true`（SGLang 为 `SGLANG_USE_MODELSCOPE=true`）和 `MODELSCOPE_CACHE`，下载的文件仍放在 `RST_FABRIC_HF_CACHE` 目录里。

**自动选择节点**

新建部署时节点选“自动选择”，填写 GPU 数量，网关会挑一个在线、开启了远程管理、引擎和镜像都允许的节点，分配空闲的 GPU 和端口：

- 空闲 GPU：没有被这个节点上其他部署占用的 GPU（已停止的部署也算占用，因为自动伸缩会再启动它；选了“全部 GPU”的部署占用整台机器）。只要 1 块时也可以分到 MIG 切片；要多块时只用整卡
- 从常用模型中选择时，每块 GPU 的显存至少要放下各自分到的那份权重
- 放置策略：**集中**优先放进已经比较满的节点，给大模型留出整台空机器；**分散**优先放进最空的节点
- 节点标签：在节点详情里给节点加标签（如 `zone=a`），部署填写标签后只考虑带有这些标签的节点
- 镜像名带 `rocm` 的只放到 AMD 节点，其他镜像只放到 NVIDIA 节点
- K8s 集群不参与自动选择（集群自己调度）

没有合适的节点时，保存会提示每个节点不符合的原因。

**节点离线自动迁移**

自动选择节点的部署默认打开“节点离线 5 分钟后迁移到其他节点”。节点停止上报 5 分钟后，网关按原来的放置设置在其他节点上重建这个部署，已登记的模型上游会改为指向新地址，并发送“部署已迁移”通知（随“节点离线”通知规则开关），审计日志记录为“部署故障迁移”。

- 原节点恢复后，它的 agent 会删除这个部署的旧容器
- 模型在节点本地目录（`/models/...`）时，其他节点上也要有同样的文件，否则新容器无法启动
- 找不到合适的节点时不迁移，日志中记录原因，节点恢复后部署照常运行
- 编辑部署时可以关闭迁移，或修改迁移时使用的标签和策略

**副本**

部署列表的操作菜单中选“副本数”，填 1–8。网关复制这个部署（镜像、模型、参数相同，名称为 `<名称>-r2`、`-r3`……，每个副本有自己的密钥），自动选择节点，优先放到还没有这个部署的节点上，并登记到原部署已登记的所有模型。网关在副本之间做负载均衡，一台节点离线时其余副本继续服务。

- 先把原部署登记为模型上游，副本才会被登记
- 减少副本数时先删除最新的副本及其上游，原部署不会被删除
- 副本默认打开节点离线自动迁移，标签和策略沿用原部署的放置设置（没有时用“分散”）
- 没有节点能放下新副本时，已经加好的副本保留，提示中列出各节点的原因
- K8s 集群上的部署不能设置副本数

**版本记录与 YAML**

- 每次修改部署配置都会保存一个版本（最近 50 个）。在部署的“…”→ **版本记录**中可以对比和恢复；恢复会重建容器。启停、改名、更换密钥不产生版本。镜像用 `latest` 这类会变动的标签时，恢复版本不会换回旧镜像，建议写明版本号
- 部署列表的“…”菜单可以导出和导入 YAML，用于备份或搬到另一套环境。导入前会先显示将新建和修改什么；按节点名和部署名匹配，文件里没提到的部署不受影响
- 导出文件中，名称像密钥的环境变量（如 `HF_TOKEN`）写成 `******`，导入时保留目标环境已有的值；**启动参数原样写出**，不要把密钥写在参数里

**模型目录**

新建部署时的“常用模型”来自模型目录。网关每天从发布站获取一次新目录（`models.json`，有签名），不用升级网关就能看到新模型。内网环境或要加入自有模型时：部署列表“…”→ **模型目录** → 下载当前目录，修改后上传。

**模型文件**

部署第一次启动时才下载模型，大模型要等很久。开启远程管理的节点（需新版 agent，K8s 集群不支持）在节点详情的 **模型文件** 中可以：

- 查看缓存：agent 扫描 `RST_FABRIC_HF_CACHE`（HuggingFace 的 `hub/models--组织--名称` 和 ModelScope 的 `modelscope/` 目录），列出模型、来源、占用空间和是否完整。每 5 分钟、模型目录增删时和任务结束后重新扫描
- 预下载：点 **下载模型**，选来源（HuggingFace / ModelScope），填模型名，可选版本（分支、标签或提交号）和多个节点。“高级”中可以指定镜像、`HF_ENDPOINT`、`HF_TOKEN`（只传给下载容器，任务结束后从数据库清除；不填时使用 agent 自身环境中的同名变量）
- 查看进度、取消任务：进度是缓存中该模型已占用的大小；取消后已下载的部分保留，显示为“未完成”，可再次下载续传或删除
- 删除缓存的模型：需确认，无法恢复。本节点有运行中的部署使用该模型时拒绝删除

下载和删除都在容器中执行：使用本节点允许列表里的镜像（未指定时优先用本机已有的 vLLM 镜像，它自带 `huggingface_hub` 和 `modelscope`；都没有时拉取允许列表中的第一个），挂载与部署相同的缓存目录，运行 `snapshot_download`。每个节点同时最多 2 个下载，其余排队。下载容器名为 `rst-fabric-mf-<任务编号>`，带标签 `rst-fabric.modeltask`，不会被当作部署或孤儿容器清理；任务结束或取消后由 agent 删除。审计日志记录为“预下载模型文件”“删除节点上的模型文件”“取消模型文件任务”。

### 4.5 用压测确定并发上限

控制台 → 模型 → 选择模型 → **压测**。填写能接受的延迟（默认 95% 的请求 2 秒内出首 Token、之后每秒不少于 10 Token）和典型的输入、输出长度，网关会从 1 个并发开始逐级加倍，直到达不到目标，再在中间取值逼近，给出满足目标的最大并发。点“设为并发上限”即可生效，超出的请求在网关排队。

- 压测请求直接发给该模型正在服务的自建上游，**线上请求在此期间会变慢**，请在空闲时进行，可随时停止
- 不占用任何 Key 的额度和项目预算，不进调用日志，也不受现有并发上限约束
- 每个请求的输入默认是随机内容，不会命中前缀缓存，所以结果偏保守；输入是英文单词，长度按引擎返回的 Token 数校准
- 想用接近真实对话的提示词，可在“提示词”中选 **ShareGPT 数据集**并上传 ShareGPT 格式的 JSON 文件（不超过 20 MB，网关不会联网下载）。网关取每段对话的第一个提问，按文件顺序最多 1000 条，和压测结果一起保存，复制设置重测时用的是同一批提问
- 压测方式选 **请求速率** 时，按填写的每秒请求数（如 0.5, 1, 2, 4 req/s，可低于 1）逐级发请求，请求按泊松过程随机到达，更接近真实流量；同时在途的请求不超过“高级选项”里的上限，超出的到达直接跳过，跳过超过 5% 即视为未达标。连续两级未达标就停止，给出满足目标的最高请求速率
- 在压测记录旁点“复制设置”，可按某次历史压测的设置重新开始
- 结果是当时所有上游合计的并发。增减上游或换显卡后请重新压测。开启了自动伸缩时，压测的负载可能触发扩容，但新增的副本不参与本次压测

### 4.6 按负载自动启停部署（可选）

同一个模型准备好多个部署后，可以让网关按负载启停它们。网关只启停已经登记到该模型的部署，不会在其他节点上新建容器。

1. 在各节点上建好部署并确认能跑起来（镜像和模型先下载好，扩容才快），逐个“登记为模型上游”
2. 控制台 → 模型 → 模型详情 → 自动伸缩 → 设置：开启，填最少、最多副本数和扩缩容条件

规则：

- **扩容**：每副本的请求数（运行中 + 排队）达到设定值，或 KV Cache 平均占用达到 90%，并持续设定时间，启动一个部署。模型加载完成、网关能访问后才分配请求；启动期间不会为同一波压力再启动第二个
- **按等待时间扩容**（高级选项，默认不使用）：可另设“排队等待”和“首 Token 时间”，任一项达到设定值并持续设定时间就扩容。取最近一分钟的第 75 百分位，至少 10 个请求，因此个别长提示词的慢请求不会触发；没有近期数据时不起作用。“排队等待”只在模型设了并发上限时有值；首 Token 时间只统计流式请求。设了这些条件后，每一项都降到设定值的一半以下才会缩容。首 Token 时间只在请求数多于副本数时起作用：每个副本最多一个请求时，慢的是模型本身，加副本没有用，既不会因此扩容，也不会因此不缩容。副本数达到模型的并发上限后，不再因等待时间扩容：多出的副本分不到请求，页面会提示调高并发上限
- **按时段**：可为一周中的时段设更高的最少副本数，例如工作日 08:30–18:00 至少 3 个，结束时间不晚于开始时间表示到次日。时间按服务器时区，提前启动的分钟数应不少于模型加载时间（设置页显示最近的启动用时）。时段只提高最少副本数，不超过最多副本数，也不启动手动停止的部署；时段结束后按普通规则缩容
- **缩容**：剩下的副本只需承担扩容条件的一半以下，并持续设定时间，停止一个。先停止分配新请求，等在途请求全部完成再停容器；超过 30 分钟仍有请求则放弃这次缩容，不会中断请求。排空途中负载回升会立即恢复
- **故障**：副本失联超过 1 分钟且低于最少副本数时，启动另一个部署。节点离线超过 1 分钟、容器出错或 30 分钟未就绪算启动失败，改用其他部署；没有其他副本在服务时，离线和超时的部署不会被停止，只告警并另外启动一个；失败的部署 5 分钟后可重试，每次失败等待时间翻倍，最长 2 小时
- **手动操作优先**：手动启动的部署不会被自动停止，手动停止的部署不会被自动启动，页面上标为“手动控制”；点“恢复自动管理”交还
- **网关重启**：状态保存在数据库里，排空会继续，已停止和启动中的部署不会收到请求。各项超时从重启后重新计时，停机期间不算
- **停用模型或上游**：伸缩暂停，重新启用后接着原来的状态，“手动控制”标记保留
- **关闭自动伸缩**：排空中的部署恢复服务，已停止的保持停止，需要时手动启动

查原因：模型详情的“自动伸缩”中，“历史”列出每次启停的时间、原因、当时的测量值和设定值、结果和启动用时，保留 90 天；需要扩容却没有扩容时，上方会显示当前原因（已达最多副本数，或逐个列出不能启动的部署及原因）。

注意：

- 模型的**并发上限**是所有副本合计，不随副本数变化。建议设为“最多副本数 × 单个 vLLM 的 `--max-num-seqs`”或不限；设得太小，请求卡在网关排队，加副本也没有用，页面会提示
- 同时登记给多个模型（包括已停用的）的部署不参与伸缩，也不计入副本数；手工填写的上游同理
- 已缩容、启动中或排空中的部署不能登记给其他模型，需先启动并等它恢复服务
- 最多副本数默认等于可伸缩的部署数（至少 2）；设得比正在运行的少，开启后会逐个停到该数量
- 准备的部署不要与其他正在运行的部署抢同一块 GPU，否则启动会因显存不足失败

## 5. 组织与额度

1. **项目**：按部门或业务系统建项目，可设项目日/月 Token 预算
2. **API Key**：在项目下为每个应用或用户创建 Key，可设：
   - 允许的模型、每分钟请求数/Token 数、最大并发
   - 日/月 Token 预算、总额度、单次最大输出 Token
   - IP 白名单、到期时间、优先级（高/中/低）

   **再次查看 Key**（1.2.1 起，默认开启）：新建的 Key 会加密保存，**创建者和管理员**可以在 Key 列表的操作菜单中选择"查看 Key"。查看前要验证身份：本地账号输入登录密码，LDAP 账号输入目录密码，单点登录 / 飞书账号输入两步验证码（未开启两步验证的，须在登录后 10 分钟内查看）。只能在控制台查看，API 令牌不能读取 Key；15 分钟内验证失败 5 次会被暂时锁定；每次查看和每次验证失败都记入审计日志（`key.reveal` / `key.reveal_failed`）。

   - 1.2.1 之前创建的 Key 当时没有保存，无法再次查看，列表中显示"未保存，无法查看"；遗失的只能删除后重建
   - 安全要求高的单位可以在"设置 → 安全"中关闭"允许再次查看 Key"。关闭时会**立即删除所有已保存的加密副本**（不可恢复），之后 Key 只在创建时显示一次；现有 Key 照常可用
   - 加密密钥不在数据库里，数据库备份泄露不会直接泄露 Key。密钥默认在首次启动时自动生成，保存在 Docker 数据卷 `secrets` 中（见第 8 节备份）；也可以在 `.env` 中用 `RST_FABRIC_SECRET_KEY` 指定（第 11 节）
3. **用量报表**：按项目/Key/模型/日期汇总费用，可导出 CSV 用于内部结算（单价在模型上设置，单位：元/百万 Token；图片和音频模型另可设置每张图片或每次调用的价格）

### 5.1 内容安全（可选）

控制台“设置 → 内容安全”，各项默认关闭，保存后立即生效：

- **敏感词**：可分别用于请求和模型回复，动作各自选择。
- **提示词注入检测**（企业版）：内置规则，可能漏判或误判。先选“仅记录”，在调用日志中观察一段时间再决定是否拦截。
- **外部审核服务**（企业版）：网关把文本 POST 到指定地址，接口约定见 [API](api.md) 的“内容安全”。网关所在主机须能访问该地址；令牌用 `RST_FABRIC_SECRET_KEY`（见第 11 节）加密保存，更换该密钥后需重新填写。“服务不可用时”选“拦截”意味着审核服务故障会中断所有被检查的调用。流式回复不送外部审核。
- License 失效后，已开启的提示词注入检测和外部审核继续生效，只能停用，不能修改

### 5.1 MCP 服务

让 Claude Code、Cursor 等工具用现有的 API Key 调用内部的 MCP 服务：

1. 控制台 → MCP 服务 → 添加服务，填写名称和服务地址（只支持 Streamable HTTP），按需填写认证信息（加密保存，保存后不再显示）
2. 选中**可用项目**。不选时任何 Key 都不能使用
3. 在操作菜单中选"测试连接并列出工具"；需要限制时，编辑服务并打开"只开放指定工具"
4. 点"接入"，把配置复制给使用者，替换其中的 Key

工具调用记录在同一页面的"调用记录"中，保留天数同调用日志。反向代理的 `proxy_read_timeout` 会断开长时间没有消息的监听流，客户端会自动重连。认证信息用第 11 节的 `RST_FABRIC_SECRET_KEY` 加密，更换该密钥后需要重新填写。

### 批量任务（夜间离线作业）

默认关闭。在“批量任务 → 设置”中开启后，应用可以用 OpenAI SDK 的 Batch API 提交离线请求（用法见 `docs/api.md`）。批量请求优先级最低，并且始终为在线请求留出模型并发上限的四分之一（至少 1 个）。**没有设置并发上限的模型无法预留**，请先填写模型的“模型并发上限”。

- **运行时段**：默认全天；只想用夜间空闲的 GPU，可设为每日 22:00–08:00（按服务器时区）。任务从创建起 24 小时后过期，所以时段不宜过短；时段结束时已开始的请求会跑完
- **同时运行的请求数**：默认 8，所有任务合计。夜间 GPU 跑不满时调大
- **数据库空间**：上传的文件和结果都存在 PostgreSQL，每个项目最多 5 GB（写满后运行中的任务会提前结束，已完成的结果保留），默认保留 30 天，也会进入数据库备份。开启前请确认磁盘空间
- **敏感内容**：文件中的提示词和回复会入库，**与项目的“留存对话内容”开关无关**；删除文件或到期后清除（已有的数据库备份不受影响）
- **反向代理**：上传文件最大 200 MB，Nginx 对 `/v1/files` 和 `/api/batches` 的 `client_max_body_size` 需不小于 `210m`（第 6 节的示例已包含）
- **不写代码也能用**：项目成员可以在“批量任务”页点“新建任务”，上传每行一个问题的 CSV 或 TXT（也支持 JSONL），选择 Key 和模型后开始。结束后在任务详情下载结果表格，或重新运行失败的请求。任务使用所选 Key 的额度和权限；Key 设置了 IP 白名单时，操作者的 IP 也要在白名单内
- **谁能看到内容**：只有项目成员和管理员可以下载结果，每次下载记入审计日志；只读用户和审计员只能看到进度
- **结束通知**：默认关闭。在“告警”页的“告警规则”中开启“批量任务结束”后，任务完成、失败或过期时各发一条消息

## 6. HTTPS（反向代理）

生产环境建议在网关前放 Nginx 终止 TLS。**必须关闭缓冲，否则流式输出会卡住。**

```nginx
server {
    listen 443 ssl http2;
    server_name ai.example.com;
    ssl_certificate     /etc/nginx/ssl/ai.crt;
    ssl_certificate_key /etc/nginx/ssl/ai.key;
    client_max_body_size 64m;   # 图片和音频上传最大 64 MiB

    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto https;
    proxy_buffering off;
    proxy_read_timeout 600s;

    location / {
        proxy_pass http://127.0.0.1:8080;
    }
    location ~ ^/(v1/files|api/batches)$ {   # 批量任务的文件最大 200 MB
        client_max_body_size 210m;
        proxy_pass http://127.0.0.1:8080;
    }
}
```

然后在 `.env` 中设置并重启（`docker compose up -d`）：

```
RST_FABRIC_COOKIE_SECURE=true
RST_FABRIC_TRUSTED_PROXIES=172.16.0.0/12,127.0.0.1   # Nginx 所在地址，用于识别真实客户端 IP（IP 白名单、登录失败限制依赖它）
```

**网关前有任何代理时都要设置 `RST_FABRIC_TRUSTED_PROXIES`。** 不设置时，网关看到的所有用户都是代理的 IP：同一 IP 登录失败 10 次会锁定 15 分钟，一个人输错密码就会让所有人无法用密码登录。日志中出现 `sign-in through a proxy that is not in RST_FABRIC_TRUSTED_PROXIES` 说明漏设了。

## 7. 监控与告警

- **告警**：控制台 → 告警，添加飞书/企业微信/钉钉机器人、Webhook 或邮件（邮件需先在“设置 → 邮件”配置 SMTP）。内置规则：预算达到 80%/用尽、推理节点故障/恢复、License 即将到期/失效
- **Prometheus / Grafana / 链路追踪**：见下文 7.1

### 7.1 可观测性 / Observability

网关自带 Prometheus 指标（`GET /metrics`，文本格式 0.0.4）和 OpenTelemetry 链路追踪（OTLP/HTTP JSON），均不依赖额外组件。示例配置在安装包的 `monitoring/` 目录（源码中为 `deploy/prometheus/`、`deploy/grafana/`）。

#### 抓取配置与安全

抓取 `http://<网关>:8080/metrics`，需带 `Authorization: Bearer <RST_FABRIC_METRICS_TOKEN>`（`install.sh` 安装时已随机生成，见 `.env`）。

> **安全提示**：指标包含模型名、项目 ID、上游地址和调用量，不是公开信息。未设置 `RST_FABRIC_METRICS_TOKEN` 时 `/metrics` 只允许网关本机直接访问，经反向代理（带 `X-Forwarded-For` 等头）或其他机器访问一律拒绝。远程抓取请务必设置令牌，并把令牌放在 Prometheus 可读的文件中（`credentials_file`），不要写进可被他人查看的配置或仓库；令牌泄露后修改 `.env` 并重启网关即可作废。

```yaml
scrape_configs:
  - job_name: rst-ai-fabric
    static_configs: [{ targets: ["10.0.0.10:8080"] }]
    authorization:
      type: Bearer
      credentials_file: /etc/prometheus/secrets/rst-fabric-metrics-token
```

完整示例：`monitoring/prometheus/prometheus.yml`；告警规则：`monitoring/prometheus/alerts.yml`（抓取失败、5xx 比例过高、模型满载拒绝、上游摘除 / 全部不可用、p95 延迟、p95 首 token 时间、排队积压、KV Cache 饱和、License 失效、链路追踪丢 span）。可用 `promtool check rules alerts.yml` 校验，阈值按实际模型调整。

#### 指标列表

所有标签取值都有界：`model` 只取控制台中配置的模型名（请求了不存在的模型记为 `unknown`），`endpoint` 为 `chat` / `completions` / `embeddings` / `rerank` / `score` / `messages`，`status` 为 `2xx` / `4xx` / `429` / `5xx`，`upstream` 为上游 `host:port`。不含 API Key、客户端 IP 等高基数标签。

| 指标 | 类型 | 标签 | 说明 |
|---|---|---|---|
| `fabric_requests_total` | counter | model, endpoint, project, status | 请求数 |
| `fabric_errors_total` | counter | model, endpoint, code | 失败请求数，按错误码：`rate_limit_rpm` / `rate_limit_tpm` / `rate_limit_concurrency`、`budget_exceeded`、`insufficient_quota`、`insufficient_balance`、`model_busy`、`upstream_unavailable`、`content_blocked`、`prompt_injection_blocked`、`moderation_blocked`、`moderation_unavailable`、`output_blocked`、`model_not_found`、`model_not_allowed`、`client_closed`，以及上游应答后的 `upstream_http_4xx` / `upstream_http_5xx` / `stream_interrupted` / `client_disconnected` 等 |
| `fabric_tokens_total` | counter | model, type（prompt / completion） | Token 数 |
| `fabric_cost_total` | counter | model | 计费金额（元） |
| `fabric_pii_masked_total` | counter | direction, kind | 已脱敏的个人信息条数：direction 为 `input`（请求）/ `output`（模型输出），kind 为 `phone` / `id_card` / `bank_card` / `email` |
| `fabric_pii_blocked_total` | counter | — | 因含个人信息被拦截（`pii_blocked`）的请求数 |
| `fabric_cache_requests_total` | counter | model, result（hit / reworded-hit / miss） | 查过响应缓存的请求数 |
| `fabric_cache_entries` / `fabric_cache_bytes` | gauge | — | 响应缓存的条数和占用内存（字节） |
| `fabric_request_duration_seconds` | histogram | model, endpoint, status | 端到端耗时（流式到最后一个分片），桶 0.05 … 300 秒 |
| `fabric_ttft_seconds` | histogram | model, endpoint | 流式首 token 时间，桶 0.025 … 60 秒 |
| `fabric_queue_seconds` | histogram | model, endpoint | 等待模型并发槽位的时间，桶 0.005 … 60 秒 |
| `fabric_upstream_request_duration_seconds` | histogram | upstream, status（含 `error`） | 每次上游 HTTP 调用（含重试）到响应体读完的耗时 |
| `fabric_upstream_attempts_total` | counter | upstream | 上游调用次数（含重试） |
| `fabric_upstream_failures_total` | counter | upstream, reason（transport / http_429 / http_5xx） | 上游调用失败次数 |
| `fabric_inflight_requests` | gauge | model | 每个模型正在处理的请求 |
| `fabric_model_queue_depth` | gauge | model | 排队等待槽位的请求 |
| `fabric_upstream_up` | gauge | model, upstream | 上游健康为 1，被摘除为 0 |
| `fabric_upstream_inflight` | gauge | model, upstream | 每个上游正在处理的请求 |
| `fabric_engine_running` / `fabric_engine_waiting` | gauge | model, upstream | vLLM 运行中 / 排队请求数 |
| `fabric_engine_kv_cache_usage_ratio` | gauge | model, upstream | vLLM KV Cache 使用率（0–1） |
| `fabric_node_up` | gauge | node | 节点 agent 60 秒内上报过为 1 |
| `fabric_node_load1`、`fabric_node_memory_total_bytes` / `_available_bytes` | gauge | node | 节点 1 分钟负载、主机内存（在线节点） |
| `fabric_gpu_utilization_ratio` | gauge | node, gpu, name | GPU 利用率（0–1，在线节点，agent 最近一次上报的值） |
| `fabric_gpu_memory_used_bytes` / `fabric_gpu_memory_total_bytes` | gauge | node, gpu, name | GPU 显存 |
| `fabric_gpu_temperature_celsius`、`fabric_gpu_power_watts` | gauge | node, gpu, name | GPU 温度、功耗 |
| `fabric_license_valid` | gauge | — | 已安装的 License 过期或失效时为 0，其余为 1。为 0 时企业版功能停用，调用不受影响 |
| `fabric_build_info` | gauge | version, goversion | 版本信息，值恒为 1 |
| `fabric_trace_spans_exported_total` / `_dropped_total` / `_failed_total`、`fabric_trace_queue_spans` | counter / gauge | — | 链路追踪导出情况（仅启用追踪时出现） |
| `go_goroutines`、`go_threads`、`go_gc_duration_seconds`、`go_memstats_*`、`go_info` | — | — | Go 运行时 |
| `process_cpu_seconds_total`、`process_resident_memory_bytes`、`process_virtual_memory_bytes`、`process_open_fds`、`process_max_fds`、`process_start_time_seconds` | — | — | 进程指标（Linux，读取 `/proc/self`） |

常用查询：

```promql
# 每个模型的 p95 延迟（成功请求）
histogram_quantile(0.95, sum by (le, model) (rate(fabric_request_duration_seconds_bucket{status="2xx"}[5m])))
# 5xx 比例
sum(rate(fabric_requests_total{status="5xx"}[5m])) / sum(rate(fabric_requests_total[5m]))
# 按错误码的失败速率
sum by (code) (rate(fabric_errors_total[5m]))
```

**本版本指标变化**（旧查询多数仍可用）：

| 旧 | 新 |
|---|---|
| `fabric_request_duration_seconds_sum` / `_count`（counter，仅成功请求） | 同名 histogram 的 `_sum` / `_count`，现包含所有请求并带 `status` 标签；只看成功请求请加 `{status="2xx"}` |
| `fabric_ttft_seconds_sum` / `_count`（counter） | 同名 histogram 的 `_sum` / `_count`，新增 `_bucket` |
| `fabric_queue_seconds_sum`（counter） | 同名 histogram，新增 `_bucket` 与 `_count` |
| `fabric_engine_kv_cache_usage` | `fabric_engine_kv_cache_usage_ratio`（旧名本版本仍输出，下个版本移除） |
| `fabric_requests_total{model,project,status}` | 新增 `endpoint` 标签；未知模型的请求记为 `model="unknown"`（原为客户端传入的任意名称） |

#### Grafana

Grafana → Dashboards → New → Import，上传 `monitoring/grafana/rst-ai-fabric.json`，选择抓取网关的 Prometheus 数据源即可。面板包括：请求速率、5xx 比例、p50/p95/p99 延迟、首 token 时间、排队时间与深度、按错误码的失败、上游健康 / 调用 / 失败 / 耗时、vLLM 运行与 KV Cache、Token 与每小时成本、GPU 节点（利用率、显存、温度、功耗、在线节点数、主机内存与负载）、Go 运行时与进程、链路追踪导出。顶部可按 `job`、`model` 和 `node` 过滤。

#### OpenTelemetry 链路追踪

设置 OTLP 端点即开启，未设置时完全关闭（无额外开销）。网关为每个请求生成：

- **SERVER span**（名称如 `POST /v1/chat/completions`）：`http.request.method`、`http.route`、`http.response.status_code`，GenAI 语义约定 `gen_ai.operation.name`、`gen_ai.request.model`（客户端请求的模型名）、`gen_ai.response.model`（实际服务的模型，含回退）、`gen_ai.request.max_tokens`、`gen_ai.usage.input_tokens` / `output_tokens`、`gen_ai.system`（尽力识别：已知云厂商域名，或暴露 vLLM 指标的上游记为 `vllm`），以及 `fabric.request_id`（与响应头 `X-Request-Id` 一致）、`fabric.project_id`、`fabric.queue_ms`、`fabric.ttft_ms`、`fabric.stream`、`fabric.upstream`。失败时带 `error.type`（错误码）；5xx 和流中断标记为 ERROR。
- **子 span**：`gateway.queue_wait`（等待模型槽位，仅设置了最大并发的模型）；每次上游调用一个 **CLIENT span**（名称如 `chat Qwen/Qwen2.5-72B`），带 `server.address`、`server.port`、`fabric.attempt`（第几次尝试）、`http.request.resend_count`、`http.response.status_code`，流式响应计时到最后一个字节。
- **不会**写入 API Key、提示词、模型输出或上游错误内容。
- **W3C Trace Context**：接受客户端的 `traceparent` / `tracestate` 作为父 span（`parentbased_*` 采样器遵从其 sampled 标志），并向上游注入 `traceparent`，vLLM 等支持 OTel 的推理服务可接上同一条链路。
- 启用追踪后，网关请求相关的日志行（如 `upstream failed`）带 `trace_id` / `span_id`，可从日志跳转到链路。

| 变量 | 默认 | 说明 |
|---|---|---|
| `OTEL_EXPORTER_OTLP_ENDPOINT` | 空（关闭） | Collector 的 OTLP/HTTP 基础地址，网关自动追加 `/v1/traces`，如 `http://otel-collector:4318` |
| `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` | 空 | 完整的 traces 地址（原样使用，优先于上一项） |
| `OTEL_EXPORTER_OTLP_HEADERS` / `OTEL_EXPORTER_OTLP_TRACES_HEADERS` | 空 | 认证等请求头，`k1=v1,k2=v2`，值需 URL 编码（如 `Authorization=Bearer%20xxx`） |
| `OTEL_EXPORTER_OTLP_TIMEOUT` / `OTEL_EXPORTER_OTLP_TRACES_TIMEOUT` | 10000 | 单次导出超时（毫秒） |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | http/json | 只支持 `http/json`；设为 `grpc` / `http/protobuf` 时记录警告并仍按 http/json 发送（端口应为 4318） |
| `OTEL_SERVICE_NAME` | rst-ai-fabric | `service.name` |
| `OTEL_RESOURCE_ATTRIBUTES` | 空 | 附加资源属性，如 `deployment.environment=prod,host.name=gw-1` |
| `OTEL_TRACES_SAMPLER` | parentbased_always_on | `always_on`、`always_off`、`traceidratio`、`parentbased_always_on`、`parentbased_always_off`、`parentbased_traceidratio` |
| `OTEL_TRACES_SAMPLER_ARG` | 1.0 | `*traceidratio` 的采样比例（0–1） |
| `OTEL_SDK_DISABLED` | false | 设为 `true` 时关闭追踪（`OTEL_TRACES_EXPORTER=none` 同效） |
| `OTEL_BSP_SCHEDULE_DELAY` / `OTEL_BSP_MAX_EXPORT_BATCH_SIZE` / `OTEL_BSP_MAX_QUEUE_SIZE` | 5000 / 512 / 2048 | 批量导出间隔（毫秒）/ 每批 span 数 / 队列上限 |

导出为后台批量发送：每 5 秒或满 512 个 span 发送一次；队列满时丢弃新 span 并计入 `fabric_trace_spans_dropped_total`，不会阻塞请求；Collector 返回 429 / 5xx 或网络错误时指数退避重试（最多 5 次，遵从 `Retry-After`）；网关正常停止时会先把队列中的 span 发完（最多等 10 秒）。Docker Compose 部署在 `.env` 中设置上述变量后 `docker compose up -d` 生效。

示例（在 `.env` 中设置）：

```bash
# Jaeger（1.35 起支持 OTLP 接收，新版本默认开启）：UI 在 16686 端口
OTEL_EXPORTER_OTLP_ENDPOINT=http://jaeger:4318

# Grafana Tempo（开启 OTLP HTTP 接收器 distributor.receivers.otlp.protocols.http）
OTEL_EXPORTER_OTLP_ENDPOINT=http://tempo:4318
# Grafana Cloud / 带认证的 Tempo 网关：
# OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=https://tempo-xxx.grafana.net/otlp/v1/traces
# OTEL_EXPORTER_OTLP_HEADERS=Authorization=Basic%20<base64(user:token)>

# OpenTelemetry Collector，生产环境抽样 10%（客户端已采样的链路照常记录）
OTEL_EXPORTER_OTLP_ENDPOINT=http://otel-collector:4318
OTEL_TRACES_SAMPLER=parentbased_traceidratio
OTEL_TRACES_SAMPLER_ARG=0.1
OTEL_RESOURCE_ATTRIBUTES=deployment.environment=prod
```

OpenTelemetry Collector 最小配置（接收网关的 OTLP/HTTP，转发到 Jaeger / Tempo 等）：

```yaml
receivers:
  otlp:
    protocols:
      http:
        endpoint: 0.0.0.0:4318
processors:
  batch: {}
exporters:
  otlp:
    endpoint: tempo:4317   # 或 jaeger:4317
    tls: { insecure: true }
service:
  pipelines:
    traces: { receivers: [otlp], processors: [batch], exporters: [otlp] }
```

Collector 的认证信息放在 `OTEL_EXPORTER_OTLP_HEADERS` 中，网关日志只会打印出错的键名，不会打印其值。

## 8. 备份与恢复

所有配置与用量都在 PostgreSQL 中。每天备份：

```bash
docker compose exec -T postgres pg_dump -U fabric -Fc fabric > fabric-$(date +%F).dump
```

恢复（会覆盖当前数据）：

```bash
docker compose stop rst-ai-fabric
docker compose exec -T postgres pg_restore -U fabric -d fabric --clean --if-exists < fabric-2026-11-08.dump
docker compose start rst-ai-fabric
```

`.env` 文件也需要备份（含数据库密码）。

**数据库备份里有明文凭据**：模型上游的 API Key、SMTP / OIDC / LDAP / 飞书密钥、告警渠道地址、部署的环境变量、双因素认证的种子都以明文保存在数据库里。备份文件请加密存放，只让管理员读取。API Key（网关发给调用方的）只存哈希；开启“再次查看 Key”时另存一份加密副本；MCP 服务和外部审核的令牌也是加密保存的。

API Key 加密密钥（用于再次查看 Key，见第 5 节）不在数据库里，需要单独备份，并且**不要和数据库备份放在一起**：

```bash
docker compose exec -T rst-ai-fabric cat /var/lib/rst-ai-fabric/secrets/key-encryption.key > key-encryption.key
chmod 600 key-encryption.key
```

如果在 `.env` 中设置了 `RST_FABRIC_SECRET_KEY`，备份 `.env` 即可。迁移到新机器时，把备份的值写进新机器 `.env` 的 `RST_FABRIC_SECRET_KEY=`。密钥丢失或更换后，已有 Key 仍可正常调用，只是不能再查看。

## 9. 升级

1.2 起可以在控制台一键升级（第 10.3 节）。下面是手动升级步骤，适用于未安装升级助手、或一键升级不可用的情况。

```bash
tar xzf rst-ai-fabric-<新版本>-linux-amd64.tar.gz && cd rst-ai-fabric-<新版本>-linux-amd64
gunzip -c images.tar.gz | docker load
cd <原安装目录>
sed -i 's/^RST_FABRIC_VERSION=.*/RST_FABRIC_VERSION=<新版本>/' .env
# 升级前先按第 8 节备份
docker compose up -d
```

数据库结构在启动时自动升级。升级不会影响 License。

**从 1.1 及更早版本升级到 1.2**（第一次启用一键升级）：除上面的步骤外，还要用新包里的 `docker-compose.yml` 替换原安装目录中的同名文件（先备份旧文件；`.env` 保留不动），再以 root 安装升级助手：

```bash
cp <原安装目录>/docker-compose.yml <原安装目录>/docker-compose.yml.bak
cp docker-compose.yml <原安装目录>/
sudo ./install.sh updater <原安装目录>
cd <原安装目录> && docker compose up -d
```

之后的版本都可以在控制台一键升级。

注意：

- 一定要在**原安装目录**执行 `docker compose up -d`。1.1 起新装的 `.env` 带有 `COMPOSE_PROJECT_NAME=rst-ai-fabric`，容器和数据卷名称不再随目录变化；在新目录运行 `install.sh` 时若检测到已有数据会直接退出并提示升级步骤
- 从 1.0 升级时保留原来的 `.env` 和 `docker-compose.yml` 即可，**不要**往 `.env` 里补 `COMPOSE_PROJECT_NAME`，否则会换成一个新的空数据卷
- 从 1.0 升级到 1.1 的行为变化：
  - `/metrics` 未设置令牌时不再对外开放（仅限本机）。已用 Prometheus 抓取的，升级前在 `.env` 设置 `RST_FABRIC_METRICS_TOKEN=<随机串>`，并在 Prometheus 配置中带上该令牌（见第 7 节）
  - API 令牌改为绑定创建人：创建人已被删除的旧令牌升级后失效，需要重新创建
  - SSO / 飞书账号不能再用本地密码登录（如曾由管理员重置过密码）

## 10. 在线升级

### 10.1 新版本提醒

网关启动约 30 秒后、之后每 24 小时，从厂商发布站下载一次版本信息 `latest.json`（几 KB），签名随响应头一起返回（内网镜像等没有该响应头时再下载 `latest.json.sig`），用程序内置的**发布签名公钥**（Ed25519，独立于 License 公钥）校验通过后才采用。签名不对、文件损坏或无法连接时什么都不会提示，只在控制台记录错误，原有信息保持不变。

- 有新版本时，管理员在**总览页**看到提醒（可“暂不提醒”，下个版本会再次提醒），“设置 → 系统 → 系统信息 → 版本”旁显示“有更新”。点“查看更新”可看当前版本之后每一个版本的更新说明（“升级前请注意”显示在最上面）、发布时间和本机架构的离线升级包下载链接，也可以点“检查更新”立即检查（30 秒内最多一次，操作记入审计日志 `system.update_check`）。普通用户看不到任何提示。
- 网关**不会自动升级自己**：由管理员在控制台点“升级”（第 10.3 节），或下载离线升级包后按第 9 节手动升级。
- 地址由 `RST_FABRIC_UPDATE_URL` 控制，默认 `https://updates.reallysec.com/releases/rst-ai-fabric/latest.json`。网关通过与在线授权相同的方式访问外网（读取 `HTTPS_PROXY` / `NO_PROXY` 环境变量）。
- **防火墙**：网关需要访问 `license.reallysec.com:443`（在线激活 License）和 `updates.reallysec.com:443`（版本信息与升级包）。不访问 GitHub 或其他站点。GPU 节点不需要任何外网访问。
- **内网隔离环境**：在 `.env` 中设置 `RST_FABRIC_UPDATE_URL=`（留空），网关不再发出任何更新检查请求，控制台显示“在线更新检查已关闭”。升级照旧使用离线安装包（第 9 节）。从 1.0 / 1.1 升级并保留原 `docker-compose.yml` 时，需把 `RST_FABRIC_UPDATE_URL: ${RST_FABRIC_UPDATE_URL-https://updates.reallysec.com/releases/rst-ai-fabric/latest.json}` 加入 compose 的 `environment`，空值才会传进容器。
- 开发版本（版本号为 `dev`）不检查更新。
- **发布目录**：每个产品在发布站有自己的目录 `releases/<仓库名小写>/`，本产品是 `releases/rst-ai-fabric/`。1.2.0 早于这个规划，默认地址是 `releases/latest.json`：每次发布都会在那里同时放一份签名的版本信息，文件地址指向 `releases/rst-ai-fabric/`，所以 1.2.0 网关照常能发现并升级新版本。一键升级时，升级助手会把 `.env` 里仍是旧默认值的 `RST_FABRIC_UPDATE_URL` 改成新地址（自定义的镜像地址和留空不受影响）；按第 9 节手动升级的，请顺手把 `.env` 里的这个地址改成新地址。

### 10.2 GPU 节点 agent 自动升级

网关镜像内置了已签名的 agent 程序（linux/amd64 与 linux/arm64）。网关升级后，节点 agent 在心跳中得知网关内置的版本，若**比自己新**，就从网关下载（`GET /api/agent/binary`，使用节点令牌，GPU 节点无需外网），校验大小、SHA-256 与发布签名，保存到 agent 的状态目录后退出，由 systemd 重启：

- `/usr/local/bin/rst-ai-fabric-agent`（只读，`ProtectSystem=strict`）启动时检查状态目录 `/var/lib/rst-ai-fabric-agent`（systemd `StateDirectory=`，以 `$STATE_DIRECTORY` 传入；也可用 `RST_FABRIC_AGENT_STATE_DIR` 指定），若有比自己新、签名有效的版本，就直接切换执行它。**每次启动都会重新校验签名**，被篡改的文件不会运行。
- 只升级不降级；新版本连续 3 次启动都没能完成一次心跳就自动回退到上一个可用版本（或安装的版本），并 24 小时内不再尝试该版本；下载失败按 1 分钟到 1 小时退避重试。旧版本文件保留到新版本心跳成功后才删除。
- 控制台 → GPU 节点的“Agent”/“Agent 版本”处，若与网关内置版本不同会显示“网关内置 x.y.z”。
- 关闭：在 service 文件中设置 `Environment=RST_FABRIC_AGENT_AUTO_UPDATE=0`。仅 Linux 支持；Windows 或开发版本 agent 不自动升级。
- 手动安装新版 agent（`install -m 755 ...`）后，状态目录里较旧的文件会被自动忽略并清理。
- 网关镜像未内置签名 agent（未签名构建）时不会提示升级，一切照旧。

**从 1.1.0 及更早版本升级时，每台 GPU 节点需手动更新一次 agent**（旧 agent 没有自动升级功能，旧 service 文件也没有状态目录）。在新版离线安装包的 `agent/` 目录中：

```bash
install -m 755 agent/rst-ai-fabric-agent /usr/local/bin/
# 用新的 service 文件（含 StateDirectory=rst-ai-fabric-agent），把原文件中的 RST_FABRIC_SERVER、RST_FABRIC_NODE_TOKEN 写入 /etc/rst-ai-fabric-agent.env（见 4.3 节），其他 Environment 行抄过来
cp agent/rst-ai-fabric-agent.service /etc/systemd/system/
systemctl daemon-reload && systemctl restart rst-ai-fabric-agent
```

之后的版本由网关自动分发。启用了远程管理（`User=` 替换 `DynamicUser=`）的节点同样需要保留 `StateDirectory=` 一行。

### 10.3 控制台一键升级

升级由网关主机上的**升级助手**（`rst-ai-fabric-updater`，root 运行的 systemd 服务）执行。网关容器不挂载 Docker socket，也不能执行任何命令：它只把“升级到某个版本”的请求和上传的离线包写进安装目录下的 `updater/spool/`，升级助手读取后用自己内置的发布签名公钥**重新校验所有文件**，并在 `updater/status.json` 中报告进度。升级助手不监听任何端口。

**安装**：`install.sh` 以 root 运行时会自动安装；否则（或已有安装）以 root 执行 `./install.sh updater <安装目录>`。查看状态：`systemctl status rst-ai-fabric-updater`、`journalctl -u rst-ai-fabric-updater`。控制台“设置 → 系统 → 一键升级”显示升级助手是否在运行。

**使用**（仅管理员，必须在控制台登录操作，API 令牌不能发起升级）：

- **在线升级**：发现新版本后，在“查看更新”或“一键升级”卡片中点“升级到 x.y.z”。只下载本机没有的镜像：PostgreSQL 镜像不变时不会重复下载，通常只需下载几十 MB 的网关镜像。
- **离线升级**：在“一键升级 → 离线升级包”上传离线安装包 `rst-ai-fabric-<版本>-linux-<架构>.tar.gz` 和它的签名文件 `.tar.gz.sig`（两者都在发布站同一目录下）。网关先校验签名、架构和版本，通过后显示包内的更新说明，才能点“升级”。

**更新说明和更新记录**：升级后管理员第一次进入控制台会看到这次更新的内容（含跳过的版本），任意一位管理员点“知道了”后不再显示。“设置 → 系统 → 更新记录”保留最近三次升级的结果、操作人、方式和更新内容，手动升级（方式显示为“命令行”）也会记录。这些内容随安装包提供，断网也能看；“查看全部版本”会打开 GitHub，需要浏览器能访问外网。

**升级步骤**（控制台实时显示）：

1. 校验签名：在线升级重新下载并校验 `latest.json`；离线升级先把包复制到升级助手自己的目录，再校验签名
2. 下载镜像（在线）或解出镜像（离线），逐个校验 SHA-256 和签名
3. 导入镜像，并核对镜像 ID 与签名的版本信息一致；从新镜像中取出新版本的 `docker-compose.yml` 和升级助手
4. 备份数据库到 `<安装目录>/backups/upgrade-<旧版本>-to-<新版本>-<时间>.dump`（保留最近 3 份）
5. 切换版本：修改 `.env` 中的 `RST_FABRIC_VERSION`，替换 `docker-compose.yml`（旧文件留作 `docker-compose.yml.bak-<旧版本>`），执行 `docker compose up -d`
6. 检查运行状态：新版本的 `/healthz` 连续 3 次正常、版本号正确（最长等 5 分钟，含数据库结构升级）

第 1–4 步失败时不做任何更改。第 5–6 步失败时**自动回滚**：恢复原来的 `.env` 和 `docker-compose.yml`，用第 4 步的备份重建数据库，再启动原版本。注意：回滚会丢弃备份之后写入的数据（升级期间几分钟内的请求日志与用量）。成功后升级助手会把自己替换为新版本带的升级助手并自动重启。

切换期间网关重启，通常 1 分钟以内，进行中的请求会中断，建议在业务低峰操作。每次升级记入审计日志：`system.upgrade_upload`、`system.upgrade_start`，结果为 `system.upgrade_result`（由新版本网关启动后记录）。网关升级后，GPU 节点 agent 照常自动升级（第 10.2 节）。

**在线下载走代理**：在 `/etc/systemd/system/rst-ai-fabric-updater.service` 中取消 `Environment=HTTPS_PROXY=...` 的注释并填写，然后执行 `systemctl daemon-reload && systemctl restart rst-ai-fabric-updater`。

**手动恢复**（只在控制台显示“回滚失败”或“已中断”时需要）：

```bash
cd <安装目录>
docker compose stop rst-ai-fabric
cp .upgrade/rollback/.env .env && cp .upgrade/rollback/docker-compose.yml docker-compose.yml   # 若文件存在
docker compose exec -T postgres psql -U fabric -d postgres -c 'DROP DATABASE fabric WITH (FORCE)' -c 'CREATE DATABASE fabric OWNER fabric'
docker compose exec -T postgres pg_restore -U fabric -d fabric --no-owner < backups/upgrade-<...>.dump
docker compose up -d
```

主备部署和 Kubernetes 不支持一键升级，见第 13.7 节和第 14 节。

关闭一键升级：停用服务（`systemctl disable --now rst-ai-fabric-updater`），或在 compose 中把 `RST_FABRIC_UPDATER_DIR` 设为空。

## 11. 环境变量

| 变量 | 默认 | 说明 |
|---|---|---|
| `RST_FABRIC_PORT` | 8080 | 对外端口（compose） |
| `RST_FABRIC_ADMIN_PASSWORD` | 随机 | 仅首次启动、无用户时创建 admin |
| `RST_FABRIC_LICENSE_SERVER` | https://license.reallysec.com | 在线授权服务器 |
| `RST_FABRIC_UPDATE_URL` | https://updates.reallysec.com/releases/rst-ai-fabric/latest.json | 新版本提醒用的签名版本信息地址；**留空关闭所有在线更新检查**（内网隔离），见第 10 节 |
| `RST_FABRIC_TIMEZONE` | Asia/Shanghai | 预算按该时区的自然日/月重置 |
| `RST_FABRIC_QUEUE_TIMEOUT` | 30 | 模型满载时最长排队秒数，超时返回 429 `model_busy` |
| `RST_FABRIC_LOG_RETENTION_DAYS` | 90 | 调用日志保留天数，0 = 永久（汇总报表不受影响）；也可在控制台“设置 → 安全”修改，保存后以控制台为准 |
| `RST_FABRIC_TRUSTED_PROXIES` | 空 | 可信反向代理 IP/CIDR，逗号分隔 |
| `RST_FABRIC_COOKIE_SECURE` | false | HTTPS 部署时设为 true |
| `RST_FABRIC_METRICS_TOKEN` | 空（安装脚本随机生成） | `/metrics` 访问令牌；为空时仅限本机访问 |
| `RST_FABRIC_DATABASE_URL` | 自带的 PostgreSQL | 使用外部数据库时的连接地址，配合第 13 节的 override 文件 |
| `RST_FABRIC_HA` | 空（关闭） | 设为 1 启用主备（企业版），见第 13 节。`single` 由 Helm chart 用于单副本 |
| `RST_FABRIC_SECRET_KEY` | 空（首次启动自动生成到 `secrets` 数据卷） | 再次查看 API Key 用的加密密钥，32 字节的 base64（`openssl rand -base64 32`）。**多台网关共用一个数据库时必须设置为相同的值**，否则在一台网关上创建的 Key 无法在另一台上查看 |
| `OTEL_EXPORTER_OTLP_ENDPOINT` 等 `OTEL_*` | 空（关闭） | OpenTelemetry 链路追踪，见 7.1 |

### 飞书登录（企业版）

1. 飞书开放平台 → 创建企业自建应用 → 添加“网页应用”能力
2. 安全设置 → 重定向 URL 添加控制台“设置 → 登录集成 → 飞书”中显示的回调地址
3. 权限管理开通“获取用户邮箱信息”“获取用户 user ID”（可选，用于用户名与管理员匹配），发布版本
4. 把 App ID、App Secret 填入控制台，指定管理员邮箱，开启。员工即可在登录页用飞书扫码登录，或在飞书工作台打开网页应用免登


### LDAP / Active Directory 登录（企业版）

License 失效后，本地账号照常登录，飞书和目录账号只有管理员可以登录，用来更换 License；换好后其他人立即恢复，账号和数据都保留。

员工用域账号和域密码在登录页直接登录（与本地账号同一个输入框，无需额外按钮）。在控制台“设置 → 登录集成 → LDAP”配置：

| 项 | Active Directory | OpenLDAP |
|---|---|---|
| 服务器地址 | `ldaps://dc01.corp.example.com:636`（或 `ldap://…:389` + StartTLS） | `ldap://ldap.example.com:389` |
| 服务账号 Bind DN | `CN=svc-fabric,OU=Service,DC=corp,DC=example,DC=com` | `cn=readonly,dc=example,dc=com` |
| 用户 Base DN | `OU=Staff,DC=corp,DC=example,DC=com` | `ou=people,dc=example,dc=com` |
| 用户过滤器 | `(&(objectClass=user)(sAMAccountName={username}))` | `(&(objectClass=inetOrgPerson)(uid={username}))` |
| 用户名 / 显示名 / 邮箱属性 | `sAMAccountName` / `displayName` / `mail` | `uid` / `displayName` 或 `cn` / `mail` |
| 用户组 | 读取用户的 `memberOf`，无需额外配置 | 填“组 Base DN”（如 `ou=groups,dc=example,dc=com`），默认组过滤器匹配 `member` / `uniqueMember` / `memberUid` |

- **允许登录的组**：留空表示目录里能搜到的用户都可登录；填写组 DN 后只有组成员可以登录
- **管理员组**：组成员每次登录时自动设为管理员，移出组后下次登录恢复默认角色（不会降级最后一个管理员）
- **默认角色**：其他人首次登录自动开通为该角色（建议“项目成员”）。关闭“自动开通”后，只有以前登录过的域账号能继续登录，新员工无法登录（用于冻结新增账号）
- **测试**：保存前点“测试连接”，输入一个域账号（可选再输入密码）即可看到解析出的 DN、显示名、所属组和将获得的角色
- 服务账号只需要目录的只读权限；生产环境请使用 `ldaps://` 或 StartTLS，自签证书把 CA 证书（PEM）粘贴到“CA 证书”中，不要开启“跳过证书校验”
- 本地账号（如 `admin`）始终用本地密码登录，即使目录中有同名用户；目录不可用时本地管理员仍能登录处理
- 域账号、SSO 和飞书账号的密码由各自的身份系统管理，控制台不能修改或重置

### 审计员与日志转发（等保，企业版）

- **审计员**：在“用户”页把账号角色设为“审计员”。审计员可以查看和导出审计日志、调用日志和用量，不能修改配置，也不能打开对话内容、Key 和系统设置。审计日志的详情是完整的，会包含上游地址等改动内容（不含密钥）；调用日志不显示上游地址，错误只显示网关的错误码。使用目录账号时，不要把审计员放进“管理员组”，否则每次登录会被设为管理员
- **日志转发**：在“设置 → 日志转发”填写日志服务器地址，先点“发送测试消息”，再启用。建议用 TLS（常用端口 6514），自签证书粘贴 CA 证书。UDP 不确认送达，网络故障时可能丢失
- 关闭转发或更换日志服务器时，网关会先把这次修改的审计记录发给原服务器（最多等 5 秒）。原服务器连不上时修改仍会生效，控制台会提示原服务器没有收到。建议在日志服务器上对 `siem.update` 事件设置告警
- 转发从启用时开始，不补发更早的记录；日志服务器故障或网关重启后会自动续传，可能有少量重复，按 `event_id` 去重
- 长时间中断时，超过日志保留天数的调用日志会被清理，不再发送；审计日志不会被清理
- 日志服务器需支持 RFC 5424 和长度前缀分帧（rsyslog、syslog-ng 默认支持），单条消息上限建议调到 64 KiB（rsyslog：`global(maxMessageSize="64k")`）。字段说明见 `docs/api.md`

## 12. 常见问题

| 现象 | 处理 |
|---|---|
| License 页显示“no hardware identifier” | 宿主机缺少 `/etc/machine-id`，执行 `systemd-machine-id-setup` 后重启服务 |
| 激活提示 max_nodes reached | 该 License 已在其他服务器激活，联系授权方释放或增加节点数 |
| 调用返回 429 `model_busy` | 模型并发已满且排队超时：提高并发上限、增加推理节点或配置降级模型 |
| 调用返回 429 `budget_exceeded` | 项目或 Key 的日/月预算用尽，在控制台调整 |
| 调用返回 502 `upstream_unavailable` | 所有上游不可达：检查 vLLM 进程与网络，模型页查看各上游健康状态 |
| 流式输出一次性返回 | 反向代理开启了缓冲，按第 6 节设置 `proxy_buffering off` |
| IP 白名单不生效/误拦截 | 网关前有代理时需设置 `RST_FABRIC_TRUSTED_PROXIES` |

查看日志：`docker compose logs -f rst-ai-fabric`

## 13. 主备高可用

> 企业版功能。自动接管需要有效的 License，没有时的行为见 13.5。社区版设置 `RST_FABRIC_HA=1` 会拒绝启动，避免两台网关同时服务。

两台网关共用一个 PostgreSQL，同一时刻只有一台（主用）提供服务，另一台（备用）随时接管。限流、排队、预算和预付费预留都在主用网关的内存里，所以**不能两台同时服务**，也不能用负载均衡把请求分给两台。

**PostgreSQL 需要自己的高可用。** 主备只解决网关主机故障：数据库停了，两台网关都不能服务。把数据库放在其中一台网关主机上，等于没有高可用。请使用已有的高可用 PostgreSQL（Patroni、云数据库等），并做好第 8 节的备份。

### 13.1 工作方式

- 主用网关用一条专用数据库连接持有一把锁，每 2 秒确认一次。备用网关每秒尝试取锁，取到之后才升级数据库结构、加载数据并开始服务，所以接管后的状态总是最新的。
- 主用网关最多在最后一次确认后 10 秒内继续服务，超时立即停止并中断进行中的请求。备用网关看到锁空出满 11 秒才接管，所以两台的服务时间不重叠。
- 主用网关正常停止时会先写完用量再交出锁，备用网关 1 秒左右接管，不用等 11 秒。

| 情况 | 中断时间 |
|---|---|
| 锁连接断开、数据库 10 秒内恢复（如快速重启） | 不切换，网关不中断 |
| 正常停止主用网关 | 约 1 秒；有未完成的请求时最多等它们 10 秒，这段时间不接新请求 |
| 主用进程崩溃 | 约 12 秒 |
| 主用主机断电、断网 | 约 17 秒（PostgreSQL 14 及以上；更早的版本依赖 TCP 探测，可能略长） |
| 数据库停机超过 10 秒 | 主用停止服务并把未写入的用量留在内存；数据库恢复后写入，1–3 秒内重新有一台开始服务 |

以上不含 keepalived 切换虚拟 IP 的时间（约 2–4 秒）。进程崩溃时，最近约 1 秒的用量记录可能丢失，与单机相同。例外：主用所在的虚拟机被整体挂起后又恢复，如果它的时钟也随之停住，恢复后最多还会服务 5 秒。

### 13.2 准备

- 两台网关主机，各自满足第 1 节要求，docker compose 2.20.2 以上，`/etc/machine-id` 不能相同（克隆的虚拟机要重新生成），时间已同步
- 一个虚拟 IP。用户、浏览器和 GPU 节点都只用这个地址
- 外部 PostgreSQL（建议 14 以上），建好库和用户：

```sql
CREATE ROLE fabric LOGIN PASSWORD '<密码>';
CREATE DATABASE fabric OWNER fabric;
```

- 网关必须**直连主库**。不要经过 PgBouncer 的 transaction / statement 模式，锁依赖会话，网关发现锁不在自己的会话里会停止服务。多节点数据库可以写多个地址：`postgres://fabric:<密码>@db1:5432,db2:5432/fabric?sslmode=require&target_session_attrs=read-write`
- 数据库切换时旧主库必须被隔离。若新旧两个主库同时可写，两台网关可能各连一个、同时服务，网关无法避免这种情况。建议使用同步复制，否则切换时会丢失最近的配置和用量
- License：每台网关主机算一个节点，**License 的 `max_nodes` 至少为 2**，见 13.5

### 13.3 安装

两台主机都解开安装包，进入目录：

```bash
cp .env.example .env && chmod 600 .env
cp ha/docker-compose.override.yml .
```

编辑两台的 `.env`。除 `RST_FABRIC_HOSTNAME` 外两台必须一致：

```bash
COMPOSE_PROJECT_NAME=rst-ai-fabric
RST_FABRIC_HOSTNAME=gateway-a          # 另一台写 gateway-b，显示在控制台
RST_FABRIC_DATABASE_URL=postgres://fabric:<密码>@<数据库地址>:5432/fabric?sslmode=require
RST_FABRIC_SECRET_KEY=<openssl rand -base64 32 生成一次，两台相同>
RST_FABRIC_METRICS_TOKEN=<随机串，两台相同>
RST_FABRIC_ADMIN_PASSWORD=<初始管理员密码，两台相同>
```

`POSTGRES_PASSWORD` 保留任意非空值即可，自带的数据库不会启动。密码中的特殊字符在地址里要做 URL 编码。然后先后在两台上执行 `./install.sh`。升级助手在主备部署中不使用，未以 root 安装的提示可以忽略。

检查：`curl -i http://<主机>:8080/readyz`，一台返回 200，另一台返回 503。管理员在“设置 → 系统 → 高可用”可以看到每台网关的名称、角色、版本和最后联络时间。

`RST_FABRIC_SECRET_KEY` 没有设置，或与正在服务的网关不同时，网关会拒绝启动并在日志中说明原因。

**单机改为主备**（需要停机）：

1. 取出现有加密密钥，填入两台的 `RST_FABRIC_SECRET_KEY`：`docker compose exec -T rst-ai-fabric cat /var/lib/rst-ai-fabric/secrets/key-encryption.key`
2. 停止网关 `docker compose stop rst-ai-fabric`，按第 8 节备份，再把备份恢复到外部数据库：`docker compose exec -T postgres pg_restore --no-owner -d '<外部数据库地址>' < fabric-<日期>.dump`
3. 在原目录放入 override 文件、修改 `.env`，执行 `docker compose up -d`。确认正常后用 `docker compose stop postgres` 停掉原来的数据库，数据卷先保留
4. 在第二台主机按上面的步骤安装

两台都要启用主备。没有设置 `RST_FABRIC_HA` 的网关发现数据库正被主备网关使用时会拒绝启动；反过来不成立，所以改造前一定要先停掉原来的单机网关。

### 13.4 虚拟 IP

`ha/keepalived.conf` 和 `ha/check_active.sh` 是 keepalived 示例。虚拟 IP 跟随 `/readyz` 返回 200 的那台，由网关决定谁是主用，keepalived 只负责移动地址：

```bash
install -o root -g root -m 755 ha/check_active.sh /etc/keepalived/check_active.sh
cp ha/keepalived.conf /etc/keepalived/keepalived.conf   # 修改网卡、本机与对端地址、虚拟 IP、端口
systemctl enable --now keepalived
```

已有负载均衡（F5、HAProxy、Nginx Plus 等）时不需要 keepalived：把两台都加为后端，健康检查用 `GET /readyz`，只转发给返回 200 的一台，检查间隔 2 秒，**不要用 `/healthz`**（备用网关也返回 200）。

HTTPS 反向代理（第 6 节）放在两台主机上时，两台的配置和证书保持一致，各自转发到本机的网关。

**GPU 节点**：`RST_FABRIC_SERVER` 填虚拟 IP 或它的域名。填某一台网关的地址，切换后节点会显示离线。切换期间 agent 的心跳会失败并自动重试，不影响正在运行的推理服务。

### 13.5 License

授权绑定主机，两台各有自己的授权状态，切换时互不覆盖。

- **在线授权**：在主用网关上激活一次即可。备用网关第一次接管时用同一个 Token 把自己激活为第二个节点，需要能访问授权服务器。如果被拒绝（`max_nodes` 不足），企业版功能只能用到宽限期结束（距最近一次联络授权服务器 3 天），反复切换也不会延长。**安装后请做一次切换演练**，在 License 页确认备用网关也是“已授权”。
- **离线授权**：两台各需要一个 `.lic`。主用网关的照常在 License 页下载指纹请求；备用网关的指纹请求在那台主机上生成：

```bash
docker compose run --rm --no-deps rst-ai-fabric fingerprint-request <客户标识> > standby-fpreq.json
```

把两个文件都发给授权方，换回的两个 `.lic` 都在控制台 License 页上传。上传备用网关的那个时，会提示已为备用网关保存，本机授权不变。没有给备用网关上传 `.lic` 时，它接管后企业版功能会停用。

**License 失效后**（两台都不可用，例如过期）：

- 主用网关继续服务；它正常停止、重启，或在控制台做主备切换（包括逐台升级），都和以前一样。
- 主用网关**异常消失**（崩溃、断电、断网）时，已经稳定在线 5 分钟以上的备用网关**不再自动接管**，日志会说明原因。原主用网关重新启动后约 11 秒恢复服务。
- 原主用网关无法恢复时，手动接管：确认它已经停止，在备用主机上执行 `docker compose restart rst-ai-fabric`（Kubernetes 删除备用 Pod），约 11 秒后开始服务。
- “设置 → 系统 → 高可用”会提示当前不会自动接管。只要其中一台的 License 有效，就仍然自动接管。

切换演练：在控制台做一次主备切换（13.6），确认另一台接管并已授权。

### 13.6 主备切换与告警

管理员在“设置 → 系统 → 高可用”点“切换到 …”。确认后：

1. 主用网关立即停止接收新请求，进行中的请求和流式输出最多再运行 10 秒，没有完成的会被中断，已产生的用量照常写入
2. 主用网关把角色交给选定的备用网关，后者 1 秒左右接管。没有未完成的请求时总中断约 1–2 秒，虚拟 IP 切换时间另计
3. 原主用网关的进程退出，由容器的重启策略（`restart: unless-stopped`，Kubernetes 默认如此）重新启动，成为备用。它不会抢回主用角色，也不会自动切回

以下情况会拒绝切换，不影响服务：没有备用网关在线；只有备用网关的 License 不可用（切换后企业版功能会停用）；备用网关的版本比数据库旧。每次切换记入审计日志 `system.ha_switchover`。

切换途中出现故障时：原主用网关崩溃，选定的备用网关约 12 秒后接管；选定的备用网关崩溃，原主用网关重启后约 11 秒恢复服务；原主用网关 45 秒内没有停完会强制退出。如果这时数据库连不上，原主用网关不再服务，但会保留还没写入的用量，等数据库恢复后写入再重启，这段等待不计入 45 秒。

**告警**：超过 5 分钟没有备用网关在线时，通过“告警”页的渠道通知一次，备用网关恢复并稳定 5 分钟后再通知一次，可在告警规则中关闭。备用网关至少稳定在线过 5 分钟才会纳入检查，所以单副本部署不会收到这条告警。

### 13.7 升级

主备部署**不能使用一键升级**：升级助手失败时会恢复整个数据库，而此时另一台网关可能正在写入。请逐台手动升级，中断只有一次主备切换。“设置 → 系统 → 升级”会按两台网关的实际版本显示当前步骤和要执行的命令：

1. 两台都导入新镜像：`gunzip -c images.tar.gz | docker load`
2. 备份数据库：`pg_dump -Fc`。`pg_dump` 的主版本不能低于数据库，升级包自带的是 17；数据库是 18 或更高时，用对应版本的 `postgres` 镜像，或在数据库服务器上执行
3. **先升级备用网关**：修改 `.env` 的 `RST_FABRIC_VERSION`，用新包的 `docker-compose.yml` 替换旧文件（先备份，控制台给出的命令会自动编号备份），执行 `docker compose up -d`。`docker-compose.override.yml` 里有本机的设置，**不要替换**；只有更新说明要求时，才对照新包的 `ha/docker-compose.override.yml` 手动合并。在控制台确认它显示新版本且为“备用”。此时数据库还没有变化，新版本起不来也不影响服务
4. **主备切换**：在控制台切换到新版本的网关，它接管时升级数据库结构
5. **再升级原主用网关**：确认新版本功能正常后，在这台上同样修改文件并执行 `docker compose up -d`，它成为新版本的备用

不要颠倒顺序，也不要在第 4 步之后让旧版本长时间当备用：数据库结构已经升级，旧版本接管不保证正常，它启动时会在日志中提示，控制台也会拒绝切换到它。新版本有问题需要退回时，先停掉两台，恢复第 2 步的备份（会丢失备份之后写入的数据），再把两台都改回旧版本启动。

## 14. Kubernetes（Helm）

Chart 在安装包的 `helm/rst-ai-fabric`（源码 `deploy/helm/rst-ai-fabric`），所有选项的说明见其中的 `values.yaml`。

**授权与节点绑定**：License 绑定主机的 `/etc/machine-id`，Pod 以只读 hostPath 读取所在节点的这个文件，换一个节点就等于换了一台网关。因此使用 License 时要用 `licensedNodes` 列出允许运行网关的节点（`kubernetes.io/hostname` 标签的值），Pod 只会调度到这些节点。不激活 License 且不启用 `ha.enabled` 时可以留空，Pod 可调度到任意节点：

- 列出的每个节点都会占用一个 License 节点数；离线授权要为每个节点各签发一个 `.lic`
- 节点重装或更换后 machine-id 会变，需要重新授权。由同一镜像克隆的节点要确认 machine-id 各不相同
- 只列一个节点时，该节点故障网关就停止服务。需要高可用请列两个节点并启用 `ha.enabled`
- 命名空间启用了 Pod Security 的 `baseline` 或 `restricted` 时不允许 hostPath，需要为该命名空间放行

```bash
kubectl create namespace ai
kubectl -n ai create secret generic fabric-secrets \
  --from-literal=secret-key="$(openssl rand -base64 32)" \
  --from-literal=admin-password='<初始管理员密码>' \
  --from-literal=metrics-token="$(openssl rand -hex 24)" \
  --from-literal=database-url='postgres://fabric:<密码>@<数据库地址>:5432/fabric?sslmode=require'

cat > fabric-values.yaml <<'EOF'
existingSecret: fabric-secrets
licensedNodes: [node-a, node-b]
ha:
  enabled: true
EOF
helm install fabric helm/rst-ai-fabric -n ai -f fabric-values.yaml
```

- **主备**：规则与第 13 节相同。两个 Pod 在两个节点上，备用的那个一直显示 `0/1 Running`，这是正常状态。Service 只把流量发给就绪的主用 Pod，不需要虚拟 IP
- **Deployment 状态**：启用 `ha.enabled` 后备用 Pod 始终不就绪，所以 Deployment 不会显示为完成，10 分钟后状态变为 `ProgressDeadlineExceeded`。`kubectl rollout status`、Argo CD 健康检查等依赖完成状态的等待会失败，请改为确认有一个网关 Pod 是 `1/1`
- **节点故障**：比第 13 节慢。备用 Pod 约 17 秒后接管，但故障节点上的 Pod 要等 Kubernetes 把节点标记为 NotReady（默认约 40–50 秒）才会从 Service 中移除，在此之前一部分新连接仍会发到故障 Pod 并超时
- **单副本**：未启用 `ha.enabled` 时只运行 1 个 Pod，不要手动扩容。它同样先在数据库中取得主用锁再服务（chart 设置 `RST_FABRIC_HA=single`，不需要 License），所以替换、驱逐 Pod 或改为主备时，新旧 Pod 不会同时服务。代价是进程崩溃后要等约 11 秒才恢复服务，数据库停机超过 10 秒时网关会停止服务，数据库恢复后自动恢复。控制台的“高可用”只显示这一个网关，不会发送备用网关离线告警
- **内网隔离**：把安装包里的两个镜像推送到内网仓库，设置 `image.registry`，需要登录时再设置 `imagePullSecrets`
- **数据库**：推荐外部 PostgreSQL。`database.bundled.enabled=true` 会启动一个单副本 PostgreSQL，没有高可用，也没有备份，只适合试用或小规模使用
- **Ingress**：流式输出要求关闭响应缓冲并放宽超时，`values.yaml` 中有 ingress-nginx 的注解示例。经过 Ingress 时设置 `config.trustedProxies`，否则 IP 白名单看到的是 Ingress 的地址
- **离线授权**：备用 Pod 的指纹请求用 `kubectl -n ai exec <备用 Pod> -- rst-ai-fabric fingerprint-request <客户标识>` 生成
- **升级**：不支持一键升级。先备份数据库，再用新版本的 chart 执行 `helm upgrade fabric helm/rst-ai-fabric -n ai -f fabric-values.yaml`。新旧 Pod 会一起替换，中断时间取决于镜像拉取和数据库结构升级，可以先在节点上拉好镜像

### 14.1 把模型部署到 K8s 集群（预览）

与网关装在哪里无关：在集群里装一个 agent 后，整个集群在控制台显示为一个节点，可以像 GPU 服务器一样部署模型。agent 主动连接网关，网关不保存集群凭证，也不需要访问集群的 API Server。

前提：集群已安装 NVIDIA 设备插件（机器上有 `nvidia.com/gpu` 资源）。要按型号选择 GPU，还需要 NVIDIA GPU Operator 或 GPU Feature Discovery 打的型号标签。

1. 控制台 → GPU 节点 → 添加节点，选择“K8s 集群”，复制安装命令。
2. 把命令中大写的占位值改成实际值，在安装包目录运行。等效的配置文件：

```yaml
# cluster-values.yaml
server: https://ai.example.com   # 集群内能访问的网关地址
token: fnd_...
storage:
  cacheClaim: hf-cache           # 已有的 PVC；多台 GPU 机器时需支持多机读写（ReadWriteMany）
  # cacheHostPath: /data/hf-cache  # 没有共享存储时改用每台机器的本地目录，二选一
  # modelsClaim: my-models       # 只读挂载到 /models，放离线模型和 LoRA 适配器
```

```bash
helm upgrade --install rst-ai-fabric-models helm/rst-ai-fabric-cluster \
  -n rst-ai-fabric-models --create-namespace -f cluster-values.yaml
```

**网关怎么访问模型**

| `service.type` | 地址 | 适合 |
|---|---|---|
| `ClusterIP`（默认） | 服务名，只在集群内有效 | 网关也在这个集群里 |
| `NodePort` | `service.address` 加部署的端口，端口需在集群的 NodePort 范围内（默认 30000–32767） | 网关在集群外 |

**权限**：agent 只在自己的命名空间内管理 Deployment、Service 和 Secret。它不会读取 Secret，但能创建 Pod 就能挂载命名空间内的任何 Secret，因此不要在这个命名空间放别的凭据。唯一的集群级权限是列出机器，用于显示 GPU；设置 `listNodes=false` 可以去掉，之后 GPU 型号不再显示，数量照常填写。能在这个命名空间创建 Pod 的人都能读到模型的密钥，请不要把它给其他用途。

**行为**

- 每个部署是一个 Pod。需要多副本时建多个部署并登记到同一个模型，由网关分流，也可以开启自动伸缩
- 修改配置时先停旧 Pod 再启新 Pod，期间该部署不可用
- GPU 不足、镜像拉取失败、存储无法挂载时，原因显示在部署的状态里
- 模型在 60 分钟内没有加载完会重新启动，大模型可调大 `models.startupTimeoutMinutes`
- agent 或网关中断时，模型 Pod 继续运行
- 修改 chart 的 `storage`、`models` 设置后，正在服务的模型不会重启，下次改配置时才生效；没启动成功的立即生效
- 集群内每张显卡的利用率和温度暂不显示

**内网隔离**：推理引擎镜像推到内网仓库后，加入 `models.allowedImages`（如 `registry.example.com/vllm/vllm-openai`），需要登录时设置 `models.imagePullSecrets`。agent 使用网关镜像，用 `image.registry` 指定仓库。

**升级**：先升级网关，再用新版安装包里的 chart 执行同一条 `helm upgrade` 命令，模型不会重启。

**卸载**：先在控制台删除该集群的部署，再执行 `helm uninstall`。否则模型 Pod 会留在集群里。
