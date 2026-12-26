# 阿里云 CDN 自动证书

VPS 上运行 `acme.sh` 使用 Let's Encrypt DNS-01 签发 `snet.ink` + `*.snet.ink` 通配符证书，并通过阿里云 DNS/CDN API 自动续期与部署：

- `issue.sh`：首次签发并部署到 `DEPLOY_ALI_CDN_DOMAIN` 中的 CDN 域名。
- `renew.sh`：由 systemd timer 每日触发，仅在证书接近到期时续期并自动重新部署。
- `snet-acme.service` / `snet-acme.timer`：systemd 定时任务。
- `aliyun.env.example`：RAM 子账号凭据模板，仅部署为 VPS 上的 `/etc/snet-acme/aliyun.env`（权限 `0600`），不要提交真实密钥。

RAM 子账号最小权限策略示例（`Resource` 使用 `*`，如需进一步收紧可限制到具体域名资源）：

```json
{
  "Version": "1",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": [
        "alidns:DescribeDomains",
        "alidns:DescribeDomainRecords",
        "alidns:AddDomainRecord",
        "alidns:UpdateDomainRecord",
        "alidns:DeleteDomainRecord",
        "cdn:SetCdnDomainSSLCertificate",
        "cdn:SetCdnDomainConfig",
        "cdn:DescribeUserDomains",
        "cdn:DescribeCdnDomainDetail",
        "cdn:DescribeCdnDomainConfigs",
        "cdn:DescribeDomainCertificateInfo"
      ],
      "Resource": "*"
    }
  ]
}
```

## 当前线上配置

- 证书：Let's Encrypt `snet.ink` + `*.snet.ink`，EC-384，自动部署到主域名 `snet.ink`、`www.snet.ink` 与 `dl.snet.ink`。
- 强制 HTTPS：三个 CDN 域名均需配置 `https_force`（`enable=on`、`https_rewrite=301`），HTTP 请求返回 301 到 HTTPS。
- 主域名：使用 `snet.ink` 作为官网主域名；`www.snet.ink` 配置 302 跳转到 `https://snet.ink`。需要先在阿里云 CDN 控制台把 `snet.ink` 添加为自定义域名并绑定 `snet-ink` 源站，再在阿里云 DNS 把 `@` 指向 CDN 分配的 CNAME（或 A/ALIAS），最后把 `DEPLOY_ALI_CDN_DOMAIN` 更新为 `snet.ink www.snet.ink dl.snet.ink` 并重跑部署。
- 定时任务：`snet-acme.timer` 已 `enabled`，每日 UTC 03:23 左右检查续期；`snet-acme.service` 手动试跑成功。
- 证书续期：`acme.sh` 记录的下次续期时间为 2027-02-21，当前证书到期时间为 2027-03-23。

VPS 安装路径：

- `acme.sh`：`/root/.acme.sh`
- 运维脚本：`/opt/snet-acme/{issue.sh,renew.sh}`
- 凭据：`/etc/snet-acme/aliyun.env`（`0600`）
- systemd units：`/etc/systemd/system/snet-acme.{service,timer}`
- 备份：`/root/snet-acme-backups/`（首次切换 DNS 前的解析记录等）
