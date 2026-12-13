; installer.iss —— Windows 桌面版安装包（Inno Setup 7.1）。
;
; 为什么要有这个文件：zip 是"绿色版"，双击 exe 就能用，但用户装完在"设置 → 应用"里
; 找不到它、开始菜单也没有入口。旧的 PowerShell 安装（install.ps1，已废弃）能补上这些，
; 却要求用户先解压再开窗口。安装包把"下载 → 双击 → 下一步"变成一条路，语义与它一致：
;   * 按当前用户安装到 %LOCALAPPDATA%\Programs\codefree2api（不要管理员）；
;   * 开始菜单建快捷方式，卸载项由安装器自己登记（"设置 → 应用"可见）；
;   * 卸载默认**不删数据**（授权、留档、日志在 %APPDATA%\codefree2api）；
;   * 开机自启是可选任务，走程序自己的 -apply-autostart（逻辑只有一份）。
;
; 编译（版本号、源目录、输出目录都由 /D 传入，脚本本身不写死）：
;   ISCC.exe /Qp /DAppVersion=1.9.0 /DArch=amd64 \
;     /DSourceDir=<仓库>\dist\staging\win-package-amd64 /DOutputDir=<仓库>\dist\release \
;     packaging\windows\installer.iss
;
; 编译器版本必须 7.1+：下面的 #if Ver 在编译期断言（ISCC.exe 的 FileVersion 资源官方
; 没填，用 PowerShell 读出是 0.0.0.0；CI 另外用 SHA-256 钉死 7.1.1 的官方安装器）。

#ifndef AppVersion
  #define AppVersion "dev"
#endif
#ifndef Arch
  #define Arch "amd64"
#endif
#ifndef SourceDir
  #define SourceDir "..\..\dist\staging\win-package-amd64"
#endif
#ifndef OutputDir
  #define OutputDir "..\..\dist\release"
#endif

; 编译器版本守卫：Ver 是 ISPP 内置的编译器版本数值，EncodeVer 把它编码成可比较的整数。
; 6.x 也能编出可安装的包，但 v1.31.4 交付的是 7.1 的安装器，版本不符时当场失败而不是悄悄降级。
#if Ver < EncodeVer(7, 1, 0)
  #error 需要 Inno Setup 7.1 或更高版本
#endif

[Setup]
; AppId 是升级识别的唯一键：换掉它，新包会被当成另一个程序（出现两份卸载项）。
AppId={{4F0D7C9A-6B21-4A8E-9C33-5E1B7D2A8F64}
AppName=CodeFree 2API
AppVersion={#AppVersion}
AppVerName=CodeFree 2API {#AppVersion}
AppPublisher=CodeFree2API
AppPublisherURL=https://github.com/angelyouyou/codefree2api
AppSupportURL=https://github.com/angelyouyou/codefree2api/issues
AppUpdatesURL=https://github.com/angelyouyou/codefree2api/releases
VersionInfoCompany=CodeFree2API
VersionInfoDescription=CodeFree 2API安装程序
VersionInfoProductName=CodeFree 2API
DefaultDirName={localappdata}\Programs\codefree2api
DefaultGroupName=CodeFree 2API
DisableDirPage=auto
DisableProgramGroupPage=yes
; 只装当前用户：装到 Program Files 需要管理员，还会把"数据目录权限"变成一道门槛。
PrivilegesRequired=lowest
; Windows 10 以下不装（与《设计文档》的目标平台一致）。
MinVersion=10.0
OutputDir={#OutputDir}
OutputBaseFilename=codefree2api_{#AppVersion}_windows_{#Arch}_desktop_setup
Compression=lzma2/max
SolidCompression=yes
; 安装向导界面仍是英文：Inno Setup 官方发行版只带英文消息，简体中文需要另取语言包；
; 应用名、快捷方式、任务描述是中文（Inno 6.3 起 .iss 允许无 BOM 的 UTF-8）。
SetupLogging=yes
UninstallDisplayIcon={app}\codefree2api-server.exe
UninstallDisplayName=CodeFree 2API
; 安装包按目标架构限定可安装的机器：amd64 包允许 x64 兼容机（含 ARM64 上的 x64 模拟），
; arm64 包只允许原生 ARM64——否则会把 ARM64 二进制装到 x64 机器上，装完跑不起来。
#if Arch == "arm64"
ArchitecturesAllowed=arm64
#else
ArchitecturesAllowed=x64compatible
#endif
; 安装/卸载前让 Restart Manager 关闭占用文件的程序：yes 在静默模式下关不掉就直接失败
; （真机手工卸载时踩过：程序在跑 → 卸载中止，目录/开始菜单/卸载项全留着），改成 force 强制关。
CloseApplications=force
RestartApplications=no
AllowNoIcons=yes
SetupIconFile=..\icons\app.ico

[Languages]
; 只声明英文：Default.isl 随编译器发行，不引入外部语言包（见上面 SetupLogging 下的说明）。
Name: "en"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "创建桌面快捷方式"; GroupDescription: "附加任务："; Flags: unchecked
; 默认不勾选：与 install.ps1 一致（不加 -Autostart 就不写计划任务/启动脚本），
; 静默安装时也不会悄悄改用户的登录项。
Name: "autostart"; Description: "开机自动启动（登录后在通知区域运行）"; GroupDescription: "附加任务："; Flags: unchecked

[Files]
Source: "{#SourceDir}\codefree2api-server.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourceDir}\快速开始.txt"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourceDir}\config.yaml.example"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourceDir}\VERSION.txt"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\CodeFree 2API"; Filename: "{app}\codefree2api-server.exe"; Comment: "本地 OpenAI 兼容网关（托盘运行）"
Name: "{autodesktop}\CodeFree 2API"; Filename: "{app}\codefree2api-server.exe"; Parameters: "-desktop"; Tasks: desktopicon

[Registry]
; 自启写 HKCU 的 Run 键，由 Inno 负责"安装时写、卸载时删"；值与程序内 -apply-autostart 同源
; （同一键名、同一数据）。程序内开关再写一次是幂等的，两条路不会写出两份配置。
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "CodeFree2API"; ValueData: """{app}\codefree2api-server.exe"" -desktop"; Tasks: autostart; Flags: uninsdeletevalue

[Run]
; 自启的降级链在程序里：注册表 Run 写不了 → 计划任务 → "启动"文件夹脚本；安装器只调一次开关。
Filename: "{app}\codefree2api-server.exe"; Parameters: "-apply-autostart on"; Flags: runhidden; Check: WizardIsTaskSelected('autostart'); StatusMsg: "正在开启开机自启…"
Filename: "{app}\codefree2api-server.exe"; Description: "启动 CodeFree 2API（通知区域运行）"; Flags: nowait postinstall skipifsilent

[UninstallRun]
; 卸载前先让运行中的实例自己退出。taskkill 不带 /F 会给进程的顶层窗口发 WM_CLOSE，
; 程序的隐藏窗口收到后走正常关闭流程（不是强杀）；不先关的话 exe 被占用删不掉，
; 卸载会留下"只剩一个 exe"的残目录（真机手工卸载时踩过）。
Filename: "{sys}\cmd.exe"; Parameters: "/c taskkill /IM codefree2api-server.exe >nul 2>&1 & ping -n 3 127.0.0.1 >nul"; Flags: runhidden waituntilterminated; RunOnceId: "StopRunningApp"
; 卸载前把自启关掉，否则"启动"文件夹/计划任务里会留下指向已删 exe 的残条。
Filename: "{app}\codefree2api-server.exe"; Parameters: "-apply-autostart off"; Flags: runhidden; RunOnceId: "DisableAutostart"

[Code]
{ install.ps1 与安装包是两条路，都装会在"设置 → 应用"里出现两条卸载项。
  这里在开始前提示一次；静默安装（CI / 批量部署）不弹框，直接继续。 }
function InitializeSetup(): Boolean;
var
  existing: String;
begin
  Result := True;
  if RegQueryStringValue(HKCU,
       'Software\Microsoft\Windows\CurrentVersion\Uninstall\codefree2api',
       'DisplayName', existing) then
  begin
    if not WizardSilent then
    begin
      if MsgBox('检测到旧版 PowerShell 安装（已废弃）「' + existing + '」。' + #13#10 +
                '建议先卸载它再继续，否则「设置 → 应用」会出现两条卸载项。' + #13#10#13#10 +
                '仍要继续安装吗？', mbConfirmation, MB_YESNO) = IDNO then
        Result := False;
    end;
  end;
end;
