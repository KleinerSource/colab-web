package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const preflightSentinel = "__JASNA_PREFLIGHT__"

type PreflightRequest struct {
	JasnaRoot     string `json:"jasna_root,omitempty"`
	WorkDir       string `json:"work_dir,omitempty"`
	DownloadDir   string `json:"download_dir,omitempty"`
	OutputDir     string `json:"output_dir,omitempty"`
	LocalCopyDir  string `json:"local_copy_dir,omitempty"`
	DriveMountDir string `json:"drive_mount_dir,omitempty"`
	UploadMode    string `json:"upload_mode,omitempty"`
	Model         string `json:"model,omitempty"`
	LTXFast       bool   `json:"ltx_fast,omitempty"`
	LTXVAEEncoder string `json:"ltx_vae_encoder,omitempty"`
	LTXVAEDecoder string `json:"ltx_vae_decoder,omitempty"`
	HTTPProxy     string `json:"http_proxy,omitempty"`
	HTTPSProxy    string `json:"https_proxy,omitempty"`
	NoProxy       string `json:"no_proxy,omitempty"`
}

type PreflightCheck struct {
	Key            string `json:"key"`
	Label          string `json:"label"`
	Status         string `json:"status"` // pass | warn | fail
	Summary        string `json:"summary"`
	Detail         string `json:"detail,omitempty"`
	RemediationCmd string `json:"remediation_cmd,omitempty"`
	RemediationDoc string `json:"remediation_doc,omitempty"`
}

type GPUDeviceInfo struct {
	Index         int     `json:"index"`
	Name          string  `json:"name"`
	DriverVersion string  `json:"driver_version"`
	MemUsedMB     float64 `json:"mem_used_mb"`
	MemTotalMB    float64 `json:"mem_total_mb"`
	UtilPercent   float64 `json:"util_percent"`
	TempC         float64 `json:"temp_c"`
	PowerW        float64 `json:"power_w"`
}

type PreflightReport struct {
	OSID              string           `json:"os_id"`
	OSVersion         string           `json:"os_version"`
	OSPrettyName      string           `json:"os_pretty_name"`
	Kernel            string           `json:"kernel"`
	Arch              string           `json:"arch"`
	IsColab           bool             `json:"is_colab"`
	IsContainer       bool             `json:"is_container"`
	PackageManager    string           `json:"package_manager"`
	Username          string           `json:"username"`
	IsRoot            bool             `json:"is_root"`
	HasSudo           bool             `json:"has_sudo"`
	PasswordlessSudo  bool             `json:"passwordless_sudo"`
	CanAutoInstallDep bool             `json:"can_auto_install_dep"`
	GPUs              []GPUDeviceInfo  `json:"gpus"`
	DriverVersion     string           `json:"driver_version,omitempty"`
	DriverMajor       int              `json:"driver_major"`
	LibCUDAOK         bool             `json:"libcuda_ok"`
	NVENCCodecs       []string         `json:"nvenc_codecs,omitempty"`
	MissingDeps       []string         `json:"missing_deps,omitempty"`
	JasnaRoot         string           `json:"jasna_root"`
	WorkDir           string           `json:"work_dir"`
	DiskFreeGB        float64          `json:"disk_free_gb"`
	DiskTotalGB       float64          `json:"disk_total_gb"`
	GitHubReachable   bool             `json:"github_reachable"`
	LatestReleaseTag  string           `json:"latest_release_tag,omitempty"`
	JasnaInstalled    bool             `json:"jasna_installed"`
	JasnaVersion      string           `json:"jasna_version,omitempty"`
	Activated         bool             `json:"activated"`
	WeightsModel      string           `json:"weights_model,omitempty"`
	WeightsBranch     string           `json:"weights_branch,omitempty"`
	WeightsReady      bool             `json:"weights_ready"`
	WeightsPresent    []string         `json:"weights_present,omitempty"`
	WeightsMissing    []string         `json:"weights_missing,omitempty"`
	WeightsPartial    []string         `json:"weights_partial,omitempty"`
	RcloneInstalled   bool             `json:"rclone_installed"`
	RcloneVersion     string           `json:"rclone_version,omitempty"`
	RcloneBinPath     string           `json:"rclone_bin_path,omitempty"`
	RcloneConfigured  bool             `json:"rclone_configured"`
	RcloneRemotes     []string         `json:"rclone_remotes,omitempty"`
	ReadyToDeploy     bool             `json:"ready_to_deploy"`
	ReadyToRun        bool             `json:"ready_to_run"`
	Checks            []PreflightCheck `json:"checks"`
	CheckedAt         string           `json:"checked_at"`
}

type osReleaseInfo struct {
	ID         string
	VersionID  string
	PrettyName string
	IDLike     string
}

func parseOSRelease(raw string) osReleaseInfo {
	var info osReleaseInfo
	for _, ln := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		k, v, ok := strings.Cut(ln, "=")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch k {
		case "ID":
			info.ID = strings.ToLower(v)
		case "VERSION_ID":
			info.VersionID = v
		case "PRETTY_NAME":
			info.PrettyName = v
		case "ID_LIKE":
			info.IDLike = strings.ToLower(v)
		}
	}
	if info.PrettyName == "" {
		if info.ID != "" {
			info.PrettyName = strings.TrimSpace(info.ID + " " + info.VersionID)
		} else {
			info.PrettyName = "Linux"
		}
	}
	return info
}

func detectPackageManager() string {
	for _, pm := range []string{"apt-get", "dnf", "yum", "pacman"} {
		if hasCmd(pm) {
			return pm
		}
	}
	return "none"
}

func detectIsColabEnv() bool {
	if fileExists("/usr/lib64-nvidia/libcuda.so.1") {
		return true
	}
	if os.Getenv("COLAB_RELEASE_TAG") != "" || os.Getenv("COLAB_GPU") != "" {
		return true
	}
	return dirExists("/content") && dirExists("/usr/local/lib/python3.10/dist-packages/google/colab")
}

func detectIsContainer() bool {
	if fileExists("/.dockerenv") || fileExists("/run/.containerenv") {
		return true
	}
	if raw, err := os.ReadFile("/proc/1/cgroup"); err == nil {
		txt := strings.ToLower(string(raw))
		if strings.Contains(txt, "docker") || strings.Contains(txt, "kubepods") || strings.Contains(txt, "containerd") || strings.Contains(txt, "lxc") {
			return true
		}
	}
	return false
}

func parseDriverMajor(ver string) int {
	majorStr, _, _ := strings.Cut(strings.TrimSpace(ver), ".")
	n, err := strconv.Atoi(strings.TrimSpace(majorStr))
	if err != nil {
		return 0
	}
	return n
}

func buildDriverRemediation(osID, osVer, idLike string, isColab bool) (cmd, doc string) {
	if isColab {
		return "", "Colab 运行时由 Google 官方维护宿主机驱动；若当前分配到的实例驱动低于 580，请在控制台停止并重新创建 GPU 实例。"
	}
	switch {
	case osID == "ubuntu" || strings.Contains(idLike, "ubuntu"):
		cmd = "sudo apt-get update && sudo apt-get install -y software-properties-common && sudo add-apt-repository -y ppa:graphics-drivers/ppa && sudo apt-get update && sudo apt-get install -y nvidia-driver-580-open && sudo reboot"
		doc = fmt.Sprintf("检测到 %s %s，需要 NVIDIA 580+ 驱动。建议通过 graphics-drivers PPA 或 NVIDIA 官方 CUDA 仓库安装 nvidia-driver-580-open 并重启服务器。", osID, osVer)
	case osID == "debian" || strings.Contains(idLike, "debian"):
		repoVer := "debian12"
		if strings.HasPrefix(osVer, "13") {
			repoVer = "debian13"
		}
		cmd = fmt.Sprintf("sudo apt-get update && sudo apt-get install -y linux-headers-$(uname -r) wget && wget -q https://developer.download.nvidia.com/compute/cuda/repos/%s/x86_64/cuda-keyring_1.1-1_all.deb && sudo dpkg -i cuda-keyring_1.1-1_all.deb && sudo apt-get update && sudo apt-get install -y nvidia-open && sudo reboot", repoVer)
		doc = fmt.Sprintf("检测到 Debian %s，需启用内核头文件并通过 NVIDIA 官方 CUDA 仓库安装 580+ 开源内核驱动，安装完成后重启服务器。", osVer)
	default:
		cmd = "nvidia-smi"
		doc = "请为当前 Linux 发行版安装 NVIDIA 580 或以上版本官方驱动（需包含 libcuda.so.1 与 NVENC 运行时）并重启主机。"
	}
	return cmd, doc
}

type depSpec struct {
	Name       string
	Cmd        string
	LibPattern string
	AptPkg     string
	DnfPkg     string
	PacmanPkg  string
}

var jasnaSystemDepSpecs = []depSpec{
	{Name: "tmux", Cmd: "tmux", AptPkg: "tmux", DnfPkg: "tmux", PacmanPkg: "tmux"},
	{Name: "curl", Cmd: "curl", AptPkg: "curl", DnfPkg: "curl", PacmanPkg: "curl"},
	{Name: "wget", Cmd: "wget", AptPkg: "wget", DnfPkg: "wget", PacmanPkg: "wget"},
	{Name: "zstd", Cmd: "zstd", AptPkg: "zstd", DnfPkg: "zstd", PacmanPkg: "zstd"},
	{Name: "tar", Cmd: "tar", AptPkg: "tar", DnfPkg: "tar", PacmanPkg: "tar"},
	{Name: "ffmpeg", Cmd: "ffmpeg", AptPkg: "ffmpeg", DnfPkg: "ffmpeg", PacmanPkg: "ffmpeg"},
	{Name: "ffprobe", Cmd: "ffprobe", AptPkg: "ffmpeg", DnfPkg: "ffmpeg", PacmanPkg: "ffmpeg"},
	{Name: "flock", Cmd: "flock", AptPkg: "util-linux", DnfPkg: "util-linux", PacmanPkg: "util-linux"},
	{Name: "libGL", LibPattern: "libGL.so.1", AptPkg: "libgl1", DnfPkg: "mesa-libGL", PacmanPkg: "libglvnd"},
	{Name: "libglib", LibPattern: "libglib-2.0.so.0", AptPkg: "libglib2.0-0", DnfPkg: "glib2", PacmanPkg: "glib2"},
}

func hasSharedLib(pattern string, ldconfigOut string) bool {
	if ldconfigOut != "" && strings.Contains(ldconfigOut, pattern) {
		return true
	}
	for _, dir := range []string{"/lib/x86_64-linux-gnu", "/usr/lib/x86_64-linux-gnu", "/usr/lib64", "/usr/lib"} {
		if fileExists(filepath.Join(dir, pattern)) {
			return true
		}
	}
	return false
}

func readLdconfigCache() string {
	for _, bin := range []string{"ldconfig", "/sbin/ldconfig", "/usr/sbin/ldconfig"} {
		out, err := exec.Command(bin, "-p").Output()
		if err == nil {
			return string(out)
		}
	}
	return ""
}

func hasCACertBundle() bool {
	for _, p := range []string{
		"/etc/ssl/certs/ca-certificates.crt",
		"/etc/pki/tls/certs/ca-bundle.crt",
		"/etc/ssl/ca-bundle.pem",
		"/etc/ssl/cert.pem",
	} {
		if fileExists(p) {
			return true
		}
	}
	return false
}

func probeRcloneVersion(binPath string) string {
	if strings.TrimSpace(binPath) == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, binPath, "version").Output()
	if err != nil {
		return ""
	}
	for _, ln := range strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n") {
		if s := strings.TrimSpace(ln); s != "" {
			return s
		}
	}
	return ""
}

func buildRclonePreflightCheck(rcloneBin, rcloneVer, rcloneCfgPath string, remotes []string, uploadMode, pm string, isRoot bool) PreflightCheck {
	chk := PreflightCheck{
		Key:   "rclone",
		Label: "远程上传组件 (rclone)",
	}
	if rcloneBin != "" {
		verLabel := strings.TrimSpace(rcloneVer)
		if verLabel == "" {
			verLabel = "rclone"
		}
		detail := "路径: " + rcloneBin
		if rcloneCfgPath != "" {
			detail += " · 配置: " + rcloneCfgPath
		}
		chk.Detail = detail
		if rcloneCfgPath != "" && len(remotes) > 0 {
			chk.Status = "pass"
			chk.Summary = fmt.Sprintf("已安装 %s，已配置远程 (%s)", verLabel, strings.Join(remotes, ", "))
		} else if rcloneCfgPath != "" {
			chk.Status = "warn"
			chk.Summary = fmt.Sprintf("已安装 %s，检测到 rclone.conf 但未解析到有效 remote", verLabel)
		} else if strings.EqualFold(strings.TrimSpace(uploadMode), "rclone") {
			chk.Status = "warn"
			chk.Summary = fmt.Sprintf("已安装 %s，当前上传通道为 rclone 但尚未下发 rclone.conf", verLabel)
		} else {
			chk.Status = "pass"
			chk.Summary = fmt.Sprintf("已安装 %s（启用 rclone 上传通道并下发 rclone.conf 后即可使用）", verLabel)
		}
		return chk
	}

	chk.Status = "warn"
	chk.Summary = "尚未安装 rclone（一键部署 Jasna 时将自动下载安装）"
	chk.Detail = "一键部署将自动从官方源下载最新静态二进制并校验 CA 证书；若直连受限会自动回退系统包管理器。"
	if pm != "" && pm != "none" {
		chk.RemediationCmd = buildPkgInstallCommand(pm, []string{"rclone"}, !isRoot)
	}
	return chk
}

func buildWeightsPreflightCheck(res LTXWeightInspectResult, jasnaInstalled bool) PreflightCheck {
	chk := PreflightCheck{
		Key:   "weights",
		Label: "LTX 模型权重缓存",
	}
	if !res.Required {
		chk.Status = "pass"
		chk.Summary = fmt.Sprintf("当前默认模型为 %s，无需额外下载 LTX 权重", res.Model)
		return chk
	}
	if res.Ready {
		chk.Status = "pass"
		chk.Summary = fmt.Sprintf("已就绪 %d 个权重文件 (%s · 分支 %s · 合计 %s)", len(res.PresentFiles), res.Model, res.Branch, fmtSizeBytes(res.TotalBytes))
		if len(res.PresentFiles) > 0 {
			chk.Detail = "已缓存文件: " + strings.Join(res.PresentFiles, ", ")
		}
		return chk
	}

	chk.Status = "warn"
	total := len(res.RequiredFiles)
	present := len(res.PresentFiles)
	missing := len(res.MissingFiles)
	partial := len(res.PartialFiles)

	switch {
	case partial > 0 && present > 0:
		chk.Summary = fmt.Sprintf("已缓存 %d/%d 个权重文件，另有 %d 个断点分片可续传（模型 %s · 分支 %s）", present, total, partial, res.Model, res.Branch)
	case partial > 0:
		chk.Summary = fmt.Sprintf("检测到 %d 个未完成断点分片，尚缺 %d/%d 个权重文件（模型 %s · 分支 %s）", partial, missing, total, res.Model, res.Branch)
	case present > 0:
		chk.Summary = fmt.Sprintf("已缓存 %d/%d 个权重文件，尚缺 %d 个（模型 %s · 分支 %s）", present, total, missing, res.Model, res.Branch)
	case jasnaInstalled:
		chk.Summary = fmt.Sprintf("尚未下载 LTX 模型权重（缺 %d/%d 个，模型 %s · 分支 %s，可在未激活状态单独预下载）", missing, total, res.Model, res.Branch)
	default:
		chk.Summary = fmt.Sprintf("尚未下载 LTX 模型权重（缺 %d/%d 个，模型 %s · 分支 %s，将在一键部署时自动预下载）", missing, total, res.Model, res.Branch)
	}
	if len(res.MissingFiles) > 0 {
		chk.Detail = "缺失文件: " + strings.Join(res.MissingFiles, ", ") + "（支持断点续传）"
	}
	return chk
}

func detectMissingPackages(pm string, includeRclone bool) (missingNames []string, installPkgs []string) {
	ldCache := readLdconfigCache()
	pkgSeen := make(map[string]bool)
	addPkg := func(apt, dnf, pac string) {
		p := apt
		switch pm {
		case "dnf", "yum":
			p = dnf
		case "pacman":
			p = pac
		}
		if p != "" && !pkgSeen[p] {
			pkgSeen[p] = true
			installPkgs = append(installPkgs, p)
		}
	}

	for _, d := range jasnaSystemDepSpecs {
		ok := false
		if d.Cmd != "" {
			ok = hasCmd(d.Cmd)
		} else if d.LibPattern != "" {
			ok = hasSharedLib(d.LibPattern, ldCache)
		}
		if !ok {
			missingNames = append(missingNames, d.Name)
			addPkg(d.AptPkg, d.DnfPkg, d.PacmanPkg)
		}
	}
	if !hasCACertBundle() {
		missingNames = append(missingNames, "ca-certificates")
		addPkg("ca-certificates", "ca-certificates", "ca-certificates")
	}
	if includeRclone && !hasCmd("rclone") {
		missingNames = append(missingNames, "rclone")
		addPkg("rclone", "rclone", "rclone")
	}
	return missingNames, installPkgs
}

func buildPkgInstallCommand(pm string, pkgs []string, needSudo bool) string {
	if len(pkgs) == 0 {
		return ""
	}
	prefix := ""
	if needSudo {
		prefix = "sudo "
	}
	joined := strings.Join(pkgs, " ")
	switch pm {
	case "apt-get":
		return fmt.Sprintf("%sapt-get update && %sDEBIAN_FRONTEND=noninteractive apt-get install -y %s ca-certificates", prefix, prefix, joined)
	case "dnf":
		return fmt.Sprintf("%sdnf install -y %s ca-certificates", prefix, joined)
	case "yum":
		return fmt.Sprintf("%syum install -y %s ca-certificates", prefix, joined)
	case "pacman":
		return fmt.Sprintf("%spacman -Sy --noconfirm %s ca-certificates", prefix, joined)
	default:
		return "请手动安装依赖: " + joined
	}
}

func queryAllGPUs() []GPUDeviceInfo {
	if !hasCmd("nvidia-smi") {
		return nil
	}
	out, err := exec.Command("nvidia-smi",
		"--query-gpu=index,name,driver_version,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw",
		"--format=csv,noheader,nounits").Output()
	if err != nil {
		return nil
	}
	var list []GPUDeviceInfo
	for _, ln := range strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		parts := strings.Split(ln, ",")
		if len(parts) < 8 {
			continue
		}
		parseF := func(s string) float64 {
			v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
			return v
		}
		idx, _ := strconv.Atoi(strings.TrimSpace(parts[0]))
		list = append(list, GPUDeviceInfo{
			Index:         idx,
			Name:          strings.TrimSpace(parts[1]),
			DriverVersion: strings.TrimSpace(parts[2]),
			UtilPercent:   parseF(parts[3]),
			MemUsedMB:     parseF(parts[4]),
			MemTotalMB:    parseF(parts[5]),
			TempC:         parseF(parts[6]),
			PowerW:        parseF(parts[7]),
		})
	}
	return list
}

func probeNVENCCodecs(jasnaRoot string) []string {
	ffmpegBin := filepath.Join(jasnaRoot, "current", "tools", "ffmpeg")
	if !isExecFile(ffmpegBin) {
		if lp, err := exec.LookPath("ffmpeg"); err == nil {
			ffmpegBin = lp
		} else {
			return nil
		}
	}
	var supported []string
	for _, codec := range []string{"hevc", "h264", "av1"} {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		cmd := exec.CommandContext(ctx, ffmpegBin, "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=duration=1:size=1280x720", "-c:v", codec+"_nvenc", "-f", "null", "-")
		if cmd.Run() == nil {
			supported = append(supported, codec)
		}
		cancel()
	}
	return supported
}

func probeGitHubRelease(httpProxy, httpsProxy string) (bool, string, string) {
	proxyStr := strings.TrimSpace(httpsProxy)
	if proxyStr == "" {
		proxyStr = strings.TrimSpace(httpProxy)
	}
	tr := &http.Transport{Proxy: http.ProxyFromEnvironment}
	if proxyStr != "" {
		if u, err := url.Parse(proxyStr); err == nil {
			tr.Proxy = http.ProxyURL(u)
		}
	}
	client := &http.Client{Transport: tr, Timeout: 8 * time.Second}
	req, _ := http.NewRequest(http.MethodGet, jasnaReleaseAPIBase+"/latest", nil)
	req.Header.Set("User-Agent", "jasna-worker/2.0")
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return false, "", err.Error()
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, "", fmt.Sprintf("GitHub API 状态码 %d", resp.StatusCode)
	}
	var meta struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&meta); err != nil {
		return false, "", err.Error()
	}
	return true, meta.TagName, ""
}

func existingWritableAnchor(targetPath string) string {
	cur := filepath.Clean(targetPath)
	for cur != "" && cur != "/" {
		if dirExists(cur) {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return "/"
}

func checkDirWritable(targetPath string) bool {
	expanded := expandHomeTilde(targetPath)
	if expanded == "" {
		return false
	}
	if isDriveMountSubpath(expanded) && !isGoogleDriveMounted() {
		return false
	}
	if st, err := os.Stat(expanded); err == nil && !st.IsDir() {
		return false
	}
	anchor := existingWritableAnchor(expanded)
	f, err := os.CreateTemp(anchor, ".jasna-perm-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

func cmdPreflight() error {
	var req PreflightRequest
	_ = json.NewDecoder(os.Stdin).Decode(&req)

	jasnaRoot := resolveJasnaRoot(req.JasnaRoot)
	workDir := resolveDefaultWorkDir(req.WorkDir)

	var osInfo osReleaseInfo
	if raw, err := os.ReadFile("/etc/os-release"); err == nil {
		osInfo = parseOSRelease(string(raw))
	} else {
		osInfo = osReleaseInfo{ID: runtime.GOOS, PrettyName: runtime.GOOS + "/" + runtime.GOARCH}
	}

	kernel := ""
	if out, err := exec.Command("uname", "-r").Output(); err == nil {
		kernel = strings.TrimSpace(string(out))
	}

	uname := ""
	if u, err := user.Current(); err == nil {
		uname = u.Username
	}
	isRoot := isRootUser()
	hasSudo := hasCmd("sudo")
	pwdlessSudo := false
	if !isRoot && hasSudo {
		pwdlessSudo = exec.Command("sudo", "-n", "true").Run() == nil
	}
	pm := detectPackageManager()
	canAuto := isRoot || pwdlessSudo
	isColab := detectIsColabEnv()
	isContainer := detectIsContainer()

	gpus := queryAllGPUs()
	drvVer := ""
	drvMajor := 0
	if len(gpus) > 0 {
		drvVer = gpus[0].DriverVersion
		drvMajor = parseDriverMajor(drvVer)
	}

	if isColab && !hasStdLibcuda() && isRoot {
		_ = ensureColabNvidiaLibs(nil)
	}
	libcudaOK := hasStdLibcuda()
	nvencCodecs := probeNVENCCodecs(jasnaRoot)

	missingDeps, installPkgs := detectMissingPackages(pm, false)

	rcloneBin := resolveRcloneBin(jasnaRoot)
	rcloneInstalled := rcloneBin != ""
	rcloneVer := ""
	if rcloneInstalled {
		rcloneVer = probeRcloneVersion(rcloneBin)
	}
	rcloneCfgPath := findRcloneConfigPath(jasnaRoot)
	rcloneConfigured := rcloneCfgPath != ""
	var rcloneRemotes []string
	if rcloneConfigured {
		rcloneRemotes = parseRcloneRemotesFromFile(rcloneCfgPath)
	}

	anchor := existingWritableAnchor(jasnaRoot)
	var diskFreeGB, diskTotalGB float64
	if totalB, _, freeB, err := diskUsageBytes(anchor); err == nil {
		if totalB > 0 {
			diskTotalGB = float64(int(float64(totalB)/(1024*1024*1024)*10)) / 10
		}
		if freeB > 0 {
			diskFreeGB = float64(int(float64(freeB)/(1024*1024*1024)*10)) / 10
		}
	}
	jasnaWritable := checkDirWritable(jasnaRoot)
	workWritable := checkDirWritable(workDir)
	for _, cfgDir := range []string{workDir, req.DownloadDir, req.OutputDir, req.LocalCopyDir} {
		if strings.TrimSpace(cfgDir) != "" && checkDirWritable(cfgDir) {
			_, _ = ensureDirReady(cfgDir, 0o755)
		}
	}
	if strings.TrimSpace(req.DriveMountDir) != "" && isGoogleDriveMounted() && checkDirWritable(req.DriveMountDir) {
		_, _ = ensureDirReady(req.DriveMountDir, 0o755)
	}

	jasnaInstalled := isExecFile(filepath.Join(jasnaRoot, "current", "jasna"))
	jasnaVer := ""
	activated := false
	if jasnaInstalled {
		if tag, rawOut, ok := detectInstalledJasnaVersion(jasnaRoot); ok {
			if tag != "" {
				jasnaVer = tag
			} else {
				jasnaVer = rawOut
			}
		}
		activated = checkActivationStatus(jasnaRoot)
	}

	ghOK, latestTag, ghErr := probeGitHubRelease(req.HTTPProxy, req.HTTPSProxy)

	var checks []PreflightCheck

	// 1. OS & Arch
	archOK := runtime.GOARCH == "amd64"
	osStatus := "pass"
	osSummary := fmt.Sprintf("%s (%s)", osInfo.PrettyName, runtime.GOARCH)
	osDetail := ""
	if kernel != "" {
		osDetail = "内核: " + kernel
	}
	if !archOK {
		osStatus = "fail"
		osSummary = fmt.Sprintf("不支持的 CPU 架构 %s（Jasna 官方包仅提供 linux/amd64）", runtime.GOARCH)
	}
	checks = append(checks, PreflightCheck{
		Key:     "os",
		Label:   "操作系统与架构",
		Status:  osStatus,
		Summary: osSummary,
		Detail:  osDetail,
	})

	// 2. Privilege & Package Manager
	privStatus := "pass"
	privSummary := "root 用户（可直接安装缺失依赖）"
	if !isRoot {
		if pwdlessSudo {
			privSummary = fmt.Sprintf("普通用户 %s（支持免密 sudo）", uname)
		} else if len(missingDeps) == 0 {
			privSummary = fmt.Sprintf("普通用户 %s（无缺失依赖，可直接部署运行）", uname)
		} else {
			privStatus = "warn"
			privSummary = fmt.Sprintf("普通用户 %s（无免密 sudo，缺少 %d 个系统包需管理员安装）", uname, len(missingDeps))
		}
	}
	checks = append(checks, PreflightCheck{
		Key:     "privilege",
		Label:   "运行权限与包管理",
		Status:  privStatus,
		Summary: privSummary,
		Detail:  fmt.Sprintf("包管理器: %s", pm),
	})

	// 3. GPU
	gpuStatus := "pass"
	gpuSummary := ""
	gpuDetail := ""
	if len(gpus) == 0 {
		gpuStatus = "fail"
		gpuSummary = "未检测到 NVIDIA GPU（nvidia-smi 不可用或无可用设备）"
	} else {
		names := make([]string, 0, len(gpus))
		details := make([]string, 0, len(gpus))
		for _, g := range gpus {
			names = append(names, fmt.Sprintf("GPU%d: %s (%.0f MB)", g.Index, g.Name, g.MemTotalMB))
			if len(gpus) > 1 {
				details = append(details, fmt.Sprintf("GPU #%d %s: 显存 %.0f/%.0f MB, 负载 %.0f%%, 温度 %.0f°C", g.Index, g.Name, g.MemUsedMB, g.MemTotalMB, g.UtilPercent, g.TempC))
			}
		}
		gpuSummary = strings.Join(names, " · ")
		if len(details) > 0 {
			gpuDetail = strings.Join(details, " | ")
		}
	}
	drvCmd, drvDoc := buildDriverRemediation(osInfo.ID, osInfo.VersionID, osInfo.IDLike, isColab)
	checks = append(checks, PreflightCheck{
		Key:            "gpu",
		Label:          "NVIDIA GPU 硬件",
		Status:         gpuStatus,
		Summary:        gpuSummary,
		Detail:         gpuDetail,
		RemediationCmd: func() string { if gpuStatus == "fail" { return drvCmd }; return "" }(),
		RemediationDoc: func() string { if gpuStatus == "fail" { return drvDoc }; return "" }(),
	})

	// 4. NVIDIA Driver >= 580
	drvStatus := "pass"
	drvSummary := fmt.Sprintf("NVIDIA 驱动 %s (满足 >= 580 要求)", drvVer)
	if len(gpus) == 0 {
		drvStatus = "fail"
		drvSummary = "未检测到 NVIDIA 驱动"
	} else if drvMajor < 580 {
		drvStatus = "fail"
		drvSummary = fmt.Sprintf("驱动版本 %s 过低（Jasna 需要 >= 580）", drvVer)
	}
	checks = append(checks, PreflightCheck{
		Key:            "nvidia_driver",
		Label:          "NVIDIA 驱动版本 (>= 580)",
		Status:         drvStatus,
		Summary:        drvSummary,
		RemediationCmd: func() string { if drvStatus != "pass" { return drvCmd }; return "" }(),
		RemediationDoc: func() string { if drvStatus != "pass" { return drvDoc }; return "" }(),
	})

	// 5. libcuda.so.1
	cudaStatus := "pass"
	cudaSummary := "libcuda.so.1 已注册到系统动态库缓存"
	if !libcudaOK {
		if isColab && fileExists("/usr/lib64-nvidia/libcuda.so.1") {
			cudaStatus = "warn"
			cudaSummary = "Colab /usr/lib64-nvidia 驱动库将在部署时自动注册到 ldconfig"
		} else {
			cudaStatus = "fail"
			cudaSummary = "未在标准库路径或 ldconfig 中检测到 libcuda.so.1"
		}
	}
	checks = append(checks, PreflightCheck{
		Key:            "libcuda",
		Label:          "CUDA 运行时库 (libcuda)",
		Status:         cudaStatus,
		Summary:        cudaSummary,
		RemediationCmd: func() string { if cudaStatus == "fail" { return "sudo ldconfig && ldconfig -p | grep libcuda.so.1" }; return "" }(),
	})

	// 6. NVENC
	nvencStatus := "pass"
	nvencSummary := "支持硬件编码: " + strings.Join(nvencCodecs, ", ")
	if len(nvencCodecs) == 0 {
		if len(gpus) == 0 || drvMajor < 580 {
			nvencStatus = "fail"
			nvencSummary = "无法测试 NVENC（GPU 或驱动未就绪）"
		} else if !hasCmd("ffmpeg") && !jasnaInstalled {
			nvencStatus = "warn"
			nvencSummary = "尚未安装 ffmpeg / Jasna，依赖安装后将自动校验 NVENC"
		} else {
			nvencStatus = "fail"
			nvencSummary = "NVENC 硬件编码测试未通过（请确认驱动与容器 GPU 权限 --gpus all / NVIDIA_DRIVER_CAPABILITIES=all）"
		}
	}
	checks = append(checks, PreflightCheck{
		Key:     "nvenc",
		Label:   "NVENC 硬件视频编码",
		Status:  nvencStatus,
		Summary: nvencSummary,
	})

	// 7. System Dependencies
	depStatus := "pass"
	depSummary := "全部基础运行依赖已就绪"
	depCmd := ""
	depDoc := ""
	if len(missingDeps) > 0 {
		depCmd = buildPkgInstallCommand(pm, installPkgs, !isRoot)
		if canAuto {
			depStatus = "warn"
			depSummary = fmt.Sprintf("缺少 %s（一键部署时将自动安装）", strings.Join(missingDeps, ", "))
		} else {
			depStatus = "fail"
			depSummary = fmt.Sprintf("缺少 %s，且当前用户无自动安装权限", strings.Join(missingDeps, ", "))
			depDoc = "请在服务器终端以 root 或 sudo 权限执行下方安装命令，完成后重新体检。"
		}
	}
	checks = append(checks, PreflightCheck{
		Key:            "deps",
		Label:          "系统基础依赖",
		Status:         depStatus,
		Summary:        depSummary,
		RemediationCmd: depCmd,
		RemediationDoc: depDoc,
	})

	// 8. Disk & Permissions
	diskStatus := "pass"
	diskSummary := fmt.Sprintf("可用空间 %.1f GiB / 总计 %.1f GiB", diskFreeGB, diskTotalGB)
	if !jasnaWritable || !workWritable {
		diskStatus = "fail"
		diskSummary = fmt.Sprintf("目录无写入权限（Jasna: %s, 工作区: %s）", jasnaRoot, workDir)
	} else if !jasnaInstalled && diskFreeGB > 0 && diskFreeGB < 80 {
		diskStatus = "fail"
		diskSummary = fmt.Sprintf("可用磁盘空间不足 80 GiB（当前仅 %.1f GiB）", diskFreeGB)
	} else if diskFreeGB > 0 && diskFreeGB < 30 {
		diskStatus = "warn"
		diskSummary = fmt.Sprintf("可用空间偏低（%.1f GiB），建议预留充足空间处理视频", diskFreeGB)
	}
	checks = append(checks, PreflightCheck{
		Key:     "disk",
		Label:   "磁盘空间与目录权限",
		Status:  diskStatus,
		Summary: diskSummary,
		Detail:  fmt.Sprintf("Jasna 目录: %s · 工作目录: %s", jasnaRoot, workDir),
	})

	// 9. GitHub Release connectivity
	netStatus := "pass"
	netSummary := "GitHub Releases 连通正常"
	if latestTag != "" {
		netSummary += "（最新发行版: " + latestTag + "）"
	}
	if !ghOK {
		if jasnaInstalled {
			netStatus = "warn"
			netSummary = "GitHub Releases 访问受限（本地已安装 Jasna，可正常离线推理；如需更新请在节点配置 HTTP/SOCKS5 代理）"
		} else {
			netStatus = "fail"
			netSummary = "无法访问 GitHub Releases 拉取 Jasna 发行包"
		}
	}
	checks = append(checks, PreflightCheck{
		Key:     "network",
		Label:   "GitHub 发行源连通性",
		Status:  netStatus,
		Summary: netSummary,
		Detail:  ghErr,
	})

	// 10. Jasna Runtime & Activation
	jasnaStatus := "warn"
	jasnaSummary := "尚未部署 Jasna（可执行一键部署）"
	if jasnaInstalled {
		if activated {
			jasnaStatus = "pass"
			jasnaSummary = fmt.Sprintf("已部署 %s 且已完成在线激活", jasnaVer)
		} else {
			jasnaStatus = "warn"
			jasnaSummary = fmt.Sprintf("已部署 %s，待输入激活码完成在线激活", jasnaVer)
		}
	}
	checks = append(checks, PreflightCheck{
		Key:     "jasna",
		Label:   "Jasna 运行时与激活状态",
		Status:  jasnaStatus,
		Summary: jasnaSummary,
	})

	// 11. Rclone & Remote Upload Component
	checks = append(checks, buildRclonePreflightCheck(rcloneBin, rcloneVer, rcloneCfgPath, rcloneRemotes, req.UploadMode, pm, isRoot))

	// 12. LTX Model Weights Cache
	weightVer := jasnaVer
	if weightVer == "" {
		weightVer = latestTag
	}
	weightRes := inspectLTXWeights(jasnaRoot, weightVer, req.Model, req.LTXFast, req.LTXVAEEncoder, req.LTXVAEDecoder)
	checks = append(checks, buildWeightsPreflightCheck(weightRes, jasnaInstalled))

	readyToDeploy := archOK && len(gpus) > 0 && drvMajor >= 580 && jasnaWritable && workWritable &&
		(jasnaInstalled || diskFreeGB == 0 || diskFreeGB >= 80) &&
		(len(missingDeps) == 0 || canAuto)
	readyToRun := jasnaInstalled && activated && len(gpus) > 0 && drvMajor >= 580 && len(nvencCodecs) > 0

	report := PreflightReport{
		OSID:              osInfo.ID,
		OSVersion:         osInfo.VersionID,
		OSPrettyName:      osInfo.PrettyName,
		Kernel:            kernel,
		Arch:              runtime.GOARCH,
		IsColab:           isColab,
		IsContainer:       isContainer,
		PackageManager:    pm,
		Username:          uname,
		IsRoot:            isRoot,
		HasSudo:           hasSudo,
		PasswordlessSudo:  pwdlessSudo,
		CanAutoInstallDep: canAuto,
		GPUs:              gpus,
		DriverVersion:     drvVer,
		DriverMajor:       drvMajor,
		LibCUDAOK:         libcudaOK,
		NVENCCodecs:       nvencCodecs,
		MissingDeps:       missingDeps,
		JasnaRoot:         jasnaRoot,
		WorkDir:           workDir,
		DiskFreeGB:        diskFreeGB,
		DiskTotalGB:       diskTotalGB,
		GitHubReachable:   ghOK,
		LatestReleaseTag:  latestTag,
		JasnaInstalled:    jasnaInstalled,
		JasnaVersion:      jasnaVer,
		Activated:         activated,
		WeightsModel:      weightRes.Model,
		WeightsBranch:     weightRes.Branch,
		WeightsReady:      weightRes.Ready,
		WeightsPresent:    weightRes.PresentFiles,
		WeightsMissing:    weightRes.MissingFiles,
		WeightsPartial:    weightRes.PartialFiles,
		RcloneInstalled:   rcloneInstalled,
		RcloneVersion:     rcloneVer,
		RcloneBinPath:     rcloneBin,
		RcloneConfigured:  rcloneConfigured,
		RcloneRemotes:     rcloneRemotes,
		ReadyToDeploy:     readyToDeploy,
		ReadyToRun:        readyToRun,
		Checks:            checks,
		CheckedAt:         utcNow(),
	}

	b, err := json.Marshal(report)
	if err != nil {
		return err
	}
	fmt.Println(preflightSentinel + string(b))
	return nil
}
