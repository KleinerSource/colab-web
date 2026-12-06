export type RcloneProviderCategory = 'oauth' | 'object' | 'protocol';

export interface RcloneFieldSpec {
  key: string;
  label: string;
  placeholder: string;
  inputType?: 'text' | 'password' | 'textarea' | 'select';
  required?: boolean;
  defaultValue?: string;
  options?: { value: string; label: string }[];
  hint?: string;
  advanced?: boolean;
}

export interface RcloneProviderPreset {
  id: string;
  category: RcloneProviderCategory;
  type: string;
  provider?: string;
  label: string;
  defaultName: string;
  authMode: 'oauth' | 'credentials';
  authorizeCmd?: string;
  description: string;
  fields: RcloneFieldSpec[];
}

export const RCLONE_PROVIDER_CATEGORIES: { id: RcloneProviderCategory; label: string }[] = [
  { id: 'oauth', label: '主流网盘 (OAuth)' },
  { id: 'object', label: '对象存储 (S3 / B2)' },
  { id: 'protocol', label: '协议与网盘 (账号/密码)' },
];

export const RCLONE_PROVIDER_PRESETS: RcloneProviderPreset[] = [
  // OAuth drives
  {
    id: 'drive',
    category: 'oauth',
    type: 'drive',
    label: 'Google Drive',
    defaultName: 'gdrive',
    authMode: 'oauth',
    authorizeCmd: 'rclone authorize "drive"',
    description: 'Google Drive 个人盘或团队盘（支持分块直传与 MD5 校验）',
    fields: [
      {
        key: 'token',
        label: 'OAuth Token JSON',
        placeholder: '粘贴 rclone authorize "drive" 输出的 JSON（可直接粘贴包含 ---> 的整段输出）',
        inputType: 'textarea',
        required: true,
      },
      {
        key: 'scope',
        label: '访问权限 (scope)',
        placeholder: 'drive',
        inputType: 'select',
        defaultValue: 'drive',
        options: [
          { value: 'drive', label: 'drive (完整读写权限)' },
          { value: 'drive.file', label: 'drive.file (仅限应用创建的文件)' },
          { value: 'drive.readonly', label: 'drive.readonly (只读)' },
        ],
      },
      { key: 'root_folder_id', label: '根目录 ID (可选)', placeholder: '留空默认 My Drive 根目录' },
      { key: 'team_drive', label: '团队盘 ID (可选)', placeholder: '共享云端硬盘 ID（如有）' },
      { key: 'client_id', label: '自定义 Client ID (可选 · 防共享 ID 限流)', placeholder: '留空使用默认，或填写 Google Cloud OAuth Client ID', advanced: true },
      { key: 'client_secret', label: '自定义 Client Secret (可选)', placeholder: '填写对应 OAuth Client Secret', inputType: 'password', advanced: true },
    ],
  },
  {
    id: 'onedrive',
    category: 'oauth',
    type: 'onedrive',
    label: 'OneDrive',
    defaultName: 'onedrive',
    authMode: 'oauth',
    authorizeCmd: 'rclone authorize "onedrive"',
    description: 'Microsoft OneDrive 个人版 / 商业版 / SharePoint',
    fields: [
      {
        key: 'token',
        label: 'OAuth Token JSON',
        placeholder: '粘贴 rclone authorize "onedrive" 输出的 JSON',
        inputType: 'textarea',
        required: true,
      },
      {
        key: 'drive_type',
        label: '账号类型 (drive_type)',
        placeholder: 'personal',
        inputType: 'select',
        defaultValue: 'personal',
        options: [
          { value: 'personal', label: 'personal (个人版)' },
          { value: 'business', label: 'business (商业版 / E5)' },
          { value: 'documentLibrary', label: 'documentLibrary (SharePoint 文档库)' },
        ],
      },
      { key: 'drive_id', label: 'Drive ID (可选)', placeholder: '商业版/个人版通常可留空（授权后自动识别）' },
      { key: 'client_id', label: '自定义 Client ID (可选)', placeholder: 'Azure App Client ID', advanced: true },
      { key: 'client_secret', label: '自定义 Client Secret (可选)', placeholder: 'Azure App Client Secret', inputType: 'password', advanced: true },
    ],
  },
  {
    id: 'dropbox',
    category: 'oauth',
    type: 'dropbox',
    label: 'Dropbox',
    defaultName: 'dropbox',
    authMode: 'oauth',
    authorizeCmd: 'rclone authorize "dropbox"',
    description: 'Dropbox 云盘存储',
    fields: [
      {
        key: 'token',
        label: 'OAuth Token JSON',
        placeholder: '粘贴 rclone authorize "dropbox" 输出的 JSON',
        inputType: 'textarea',
        required: true,
      },
      { key: 'client_id', label: 'App Key (可选)', placeholder: '自定义 Dropbox App Key', advanced: true },
      { key: 'client_secret', label: 'App Secret (可选)', placeholder: '自定义 Dropbox App Secret', inputType: 'password', advanced: true },
    ],
  },
  {
    id: 'box',
    category: 'oauth',
    type: 'box',
    label: 'Box',
    defaultName: 'box',
    authMode: 'oauth',
    authorizeCmd: 'rclone authorize "box"',
    description: 'Box 企业/个人云盘',
    fields: [
      {
        key: 'token',
        label: 'OAuth Token JSON',
        placeholder: '粘贴 rclone authorize "box" 输出的 JSON',
        inputType: 'textarea',
        required: true,
      },
      { key: 'client_id', label: 'Client ID (可选)', placeholder: 'Box OAuth Client ID', advanced: true },
      { key: 'client_secret', label: 'Client Secret (可选)', placeholder: 'Box OAuth Client Secret', inputType: 'password', advanced: true },
    ],
  },
  {
    id: 'pcloud',
    category: 'oauth',
    type: 'pcloud',
    label: 'pCloud',
    defaultName: 'pcloud',
    authMode: 'oauth',
    authorizeCmd: 'rclone authorize "pcloud"',
    description: 'pCloud（支持美国区 api.pcloud.com 与欧洲区 eapi.pcloud.com）',
    fields: [
      {
        key: 'token',
        label: 'OAuth Token JSON',
        placeholder: '粘贴 rclone authorize "pcloud" 输出的 JSON',
        inputType: 'textarea',
        required: true,
      },
      {
        key: 'hostname',
        label: '区域网关 (可选)',
        placeholder: 'api.pcloud.com',
        inputType: 'select',
        defaultValue: 'api.pcloud.com',
        options: [
          { value: 'api.pcloud.com', label: '美国区 (api.pcloud.com)' },
          { value: 'eapi.pcloud.com', label: '欧洲区 (eapi.pcloud.com)' },
        ],
      },
      { key: 'client_id', label: 'Client ID (可选)', placeholder: 'pCloud Client ID', advanced: true },
      { key: 'client_secret', label: 'Client Secret (可选)', placeholder: 'pCloud Client Secret', inputType: 'password', advanced: true },
    ],
  },
  {
    id: 'yandex',
    category: 'oauth',
    type: 'yandex',
    label: 'Yandex Disk',
    defaultName: 'yandex',
    authMode: 'oauth',
    authorizeCmd: 'rclone authorize "yandex"',
    description: 'Yandex Disk 网盘',
    fields: [
      {
        key: 'token',
        label: 'OAuth Token JSON',
        placeholder: '粘贴 rclone authorize "yandex" 输出的 JSON',
        inputType: 'textarea',
        required: true,
      },
      { key: 'client_id', label: 'Client ID (可选)', placeholder: 'Yandex OAuth Client ID', advanced: true },
      { key: 'client_secret', label: 'Client Secret (可选)', placeholder: 'Yandex OAuth Client Secret', inputType: 'password', advanced: true },
    ],
  },

  // Object Storage (S3 / B2)
  {
    id: 's3_r2',
    category: 'object',
    type: 's3',
    provider: 'Cloudflare',
    label: 'Cloudflare R2',
    defaultName: 'r2',
    authMode: 'credentials',
    description: 'Cloudflare R2 对象存储（免出口流量费，推荐搭配 R2 API Token）',
    fields: [
      { key: 'access_key_id', label: 'Access Key ID', placeholder: 'R2 API Access Key ID', required: true },
      { key: 'secret_access_key', label: 'Secret Access Key', placeholder: 'R2 Secret Access Key', inputType: 'password', required: true },
      { key: 'endpoint', label: 'Endpoint URL', placeholder: 'https://<account_id>.r2.cloudflarestorage.com', required: true },
    ],
  },
  {
    id: 's3_oss',
    category: 'object',
    type: 's3',
    provider: 'Alibaba',
    label: '阿里云 OSS',
    defaultName: 'oss',
    authMode: 'credentials',
    description: '阿里云对象存储 OSS（S3 兼容模式）',
    fields: [
      { key: 'access_key_id', label: 'AccessKey ID', placeholder: '阿里云 AccessKey ID', required: true },
      { key: 'secret_access_key', label: 'AccessKey Secret', placeholder: '阿里云 AccessKey Secret', inputType: 'password', required: true },
      { key: 'endpoint', label: 'Endpoint', placeholder: 'oss-cn-hangzhou.aliyuncs.com', required: true },
    ],
  },
  {
    id: 's3_cos',
    category: 'object',
    type: 's3',
    provider: 'TencentCOS',
    label: '腾讯云 COS',
    defaultName: 'cos',
    authMode: 'credentials',
    description: '腾讯云对象存储 COS（S3 兼容模式）',
    fields: [
      { key: 'access_key_id', label: 'SecretId', placeholder: '腾讯云 API SecretId', required: true },
      { key: 'secret_access_key', label: 'SecretKey', placeholder: '腾讯云 API SecretKey', inputType: 'password', required: true },
      { key: 'endpoint', label: 'Endpoint', placeholder: 'cos.ap-shanghai.myqcloud.com', required: true },
    ],
  },
  {
    id: 's3_aws',
    category: 'object',
    type: 's3',
    provider: 'AWS',
    label: 'AWS S3',
    defaultName: 's3',
    authMode: 'credentials',
    description: 'Amazon S3 标准对象存储',
    fields: [
      { key: 'access_key_id', label: 'Access Key ID', placeholder: 'AKIA...', required: true },
      { key: 'secret_access_key', label: 'Secret Access Key', placeholder: 'Secret Key', inputType: 'password', required: true },
      { key: 'region', label: 'Region', placeholder: 'us-east-1', defaultValue: 'us-east-1' },
      { key: 'endpoint', label: '自定义 Endpoint (可选)', placeholder: '留空使用 AWS 默认地域节点' },
    ],
  },
  {
    id: 's3_minio',
    category: 'object',
    type: 's3',
    provider: 'Minio',
    label: 'MinIO / 自建 S3',
    defaultName: 'minio',
    authMode: 'credentials',
    description: 'MinIO、Garage、Ceph RGW 或其他自建 S3 兼容存储',
    fields: [
      { key: 'access_key_id', label: 'Access Key', placeholder: 'MinIO Access Key', required: true },
      { key: 'secret_access_key', label: 'Secret Key', placeholder: 'MinIO Secret Key', inputType: 'password', required: true },
      { key: 'endpoint', label: 'Endpoint URL', placeholder: 'https://minio.example.com:9000', required: true },
      { key: 'region', label: 'Region (可选)', placeholder: 'us-east-1' },
    ],
  },
  {
    id: 'b2',
    category: 'object',
    type: 'b2',
    label: 'Backblaze B2',
    defaultName: 'b2',
    authMode: 'credentials',
    description: 'Backblaze B2 原生协议存储（支持 SHA1 校验）',
    fields: [
      { key: 'account', label: 'Account ID / keyID', placeholder: 'Backblaze keyID', required: true },
      { key: 'key', label: 'Application Key', placeholder: 'Application Key', inputType: 'password', required: true },
    ],
  },

  // Protocol & Account-based drives
  {
    id: 'webdav',
    category: 'protocol',
    type: 'webdav',
    label: 'WebDAV / AList / 坚果云',
    defaultName: 'alist',
    authMode: 'credentials',
    description: '连接 AList、OpenList、Nextcloud、ownCloud、坚果云或群晖/威联通 WebDAV（密码自动加密）',
    fields: [
      { key: 'url', label: 'WebDAV 地址 (URL)', placeholder: 'https://alist.example.com/dav', required: true },
      {
        key: 'vendor',
        label: '服务端类型 (vendor)',
        placeholder: 'other',
        inputType: 'select',
        defaultValue: 'other',
        options: [
          { value: 'other', label: '通用 WebDAV / AList / OpenList / 坚果云' },
          { value: 'nextcloud', label: 'Nextcloud' },
          { value: 'owncloud', label: 'ownCloud' },
          { value: 'sharepoint', label: 'SharePoint' },
        ],
      },
      { key: 'user', label: '用户名', placeholder: 'WebDAV 用户名' },
      { key: 'pass', label: '密码 / 应用密码', placeholder: '明文输入即可，后端自动 rclone obscure 加密', inputType: 'password' },
    ],
  },
  {
    id: 'sftp',
    category: 'protocol',
    type: 'sftp',
    label: 'SFTP / SSH 服务器',
    defaultName: 'sftp',
    authMode: 'credentials',
    description: '通过 SSH / SFTP 挂载远端主机或 NAS 文件系统',
    fields: [
      { key: 'host', label: '主机地址', placeholder: '192.168.1.100 或 files.example.com', required: true },
      { key: 'port', label: '端口', placeholder: '22', defaultValue: '22' },
      { key: 'user', label: '用户名', placeholder: 'root', required: true },
      { key: 'pass', label: '密码 (与私钥二选一)', placeholder: '自动 obscure 加密保存', inputType: 'password' },
      { key: 'key_file', label: '节点本地私钥路径 (可选)', placeholder: '/root/.ssh/id_ed25519' },
    ],
  },
  {
    id: 'ftp',
    category: 'protocol',
    type: 'ftp',
    label: 'FTP / FTPS',
    defaultName: 'ftp',
    authMode: 'credentials',
    description: '标准 FTP 或显式 FTPS 文件服务',
    fields: [
      { key: 'host', label: '主机地址', placeholder: 'ftp.example.com', required: true },
      { key: 'port', label: '端口', placeholder: '21', defaultValue: '21' },
      { key: 'user', label: '用户名', placeholder: 'ftpuser', required: true },
      { key: 'pass', label: '密码', placeholder: '自动 obscure 加密保存', inputType: 'password' },
      {
        key: 'explicit_tls',
        label: '启用显式 FTPS',
        placeholder: 'false',
        inputType: 'select',
        defaultValue: 'false',
        options: [
          { value: 'false', label: '否 (标准 FTP)' },
          { value: 'true', label: '是 (FTPS / TLS)' },
        ],
      },
    ],
  },
  {
    id: 'smb',
    category: 'protocol',
    type: 'smb',
    label: 'SMB / NAS 共享',
    defaultName: 'smb',
    authMode: 'credentials',
    description: 'Windows 文件共享或 NAS SMB 共享（路径形如 smb:共享名/目录）',
    fields: [
      { key: 'host', label: '主机地址', placeholder: '192.168.1.20', required: true },
      { key: 'user', label: '用户名', placeholder: 'nasuser', required: true },
      { key: 'pass', label: '密码', placeholder: '自动 obscure 加密保存', inputType: 'password' },
      { key: 'domain', label: '域 (可选)', placeholder: 'WORKGROUP' },
    ],
  },
  {
    id: 'mega',
    category: 'protocol',
    type: 'mega',
    label: 'MEGA',
    defaultName: 'mega',
    authMode: 'credentials',
    description: 'MEGA 加密云盘（注意：暂不支持两步验证开启的账号）',
    fields: [
      { key: 'user', label: 'MEGA 邮箱', placeholder: 'you@example.com', required: true },
      { key: 'pass', label: 'MEGA 密码', placeholder: '自动 obscure 加密保存', inputType: 'password', required: true },
    ],
  },
  {
    id: 'pikpak',
    category: 'protocol',
    type: 'pikpak',
    label: 'PikPak',
    defaultName: 'pikpak',
    authMode: 'credentials',
    description: 'PikPak 云盘账号',
    fields: [
      { key: 'user', label: 'PikPak 账号/邮箱', placeholder: 'you@example.com', required: true },
      { key: 'pass', label: 'PikPak 密码', placeholder: '自动 obscure 加密保存', inputType: 'password', required: true },
    ],
  },
];

const OAUTH_REMOTE_TYPES = new Set(['drive', 'onedrive', 'dropbox', 'box', 'pcloud', 'yandex']);

export function isOAuthRemoteType(type?: string): boolean {
  return OAUTH_REMOTE_TYPES.has((type || '').trim().toLowerCase());
}

export function matchRcloneProviderPreset(
  type?: string,
  provider?: string
): RcloneProviderPreset | null {
  const t = (type || '').trim().toLowerCase();
  const pv = (provider || '').trim().toLowerCase();
  if (t === 's3') {
    if (pv === 'cloudflare') {
      return RCLONE_PROVIDER_PRESETS.find((p) => p.id === 's3_r2') || null;
    }
    if (pv === 'alibaba') {
      return RCLONE_PROVIDER_PRESETS.find((p) => p.id === 's3_oss') || null;
    }
    if (pv === 'tencentcos') {
      return RCLONE_PROVIDER_PRESETS.find((p) => p.id === 's3_cos') || null;
    }
    if (pv === 'minio') {
      return RCLONE_PROVIDER_PRESETS.find((p) => p.id === 's3_minio') || null;
    }
    return RCLONE_PROVIDER_PRESETS.find((p) => p.id === 's3_aws') || null;
  }
  return RCLONE_PROVIDER_PRESETS.find((p) => p.type.toLowerCase() === t) || null;
}

export const RCLONE_OAUTH_AUTH_SNIPPETS: { id: string; label: string; cmd: string }[] = [
  { id: 'drive', label: 'Google Drive', cmd: 'rclone authorize "drive"' },
  { id: 'onedrive', label: 'OneDrive', cmd: 'rclone authorize "onedrive"' },
  { id: 'dropbox', label: 'Dropbox', cmd: 'rclone authorize "dropbox"' },
  { id: 'box', label: 'Box', cmd: 'rclone authorize "box"' },
  { id: 'pcloud', label: 'pCloud', cmd: 'rclone authorize "pcloud"' },
  { id: 'yandex', label: 'Yandex', cmd: 'rclone authorize "yandex"' },
];
