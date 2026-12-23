# repo-leak-scanner

สแกน repo บน GitHub หารหัสลับที่หลุด (API key, token, password) วันละครั้ง แล้วโชว์ผลบนหน้าเว็บ + แจ้งเข้า Discord เมื่อเจอจุดใหม่

โปรเจกต์การฝึก DevSecOps: Docker → CI → Kubernetes (k3s) → AWS ด้วย Terraform พร้อมโดเมนจริงและ HTTPS

## ทำงานยังไง

```text
scanner (CronJob, daily 10:00) ──┬──> github.com   clone → gitleaks
                                 ├──> Postgres     save results
                                 └──> Discord      new findings only

browser ──https──> Traefik ──> web ×2 ──> Postgres
```

- Go binary ตัวเดียว ใช้เป็นทั้ง scanner (`scan`) และหน้าเว็บ (`serve`)
- **ไม่เก็บตัวรหัส** เก็บแค่ rule / ไฟล์ / บรรทัด / commit ถ้า db หลุด รหัสก็ไม่หลุดตาม
- สแกนได้เฉพาะ repo ที่ตั้งไว้ใน `REPOS` (รับแค่ `https://github.com/owner/repo`) ไม่มีช่องให้พิมพ์ URL บนเว็บ

## ความปลอดภัยที่ทำ

| ส่วน | ทำอะไร |
|---|---|
| Image | multi-stage, รันแบบ non-root, build gitleaks เองจาก source ทำให้ Trivy ลดจาก 44 เหลือ 0 |
| CI | Gitleaks, Semgrep, ShellCheck, Trivy, เซ็น image ด้วย cosign และต้องผ่าน PR + CI เขียวก่อนถึงจะ merge ได้ |
| K8s | Pod Security `restricted`, root filesystem อ่านอย่างเดียว, ตัด capabilities, AppArmor ให้ db, อ้าง image ด้วย digest |
| Network | NetworkPolicy ปิดทุกทางก่อน แล้วเปิดเฉพาะที่ใช้ (scanner ออกได้แค่ 443 และเข้า IP ภายในไม่ได้) |
| Secret | สร้างบนเครื่องที่รัน ไม่อยู่ใน Git ส่วน webhook อ่านจากไฟล์ (บน AWS ดึงจาก SSM) |
| AWS | SSH เปิดแค่ IP ตัวเอง, ไม่เปิด 6443, IMDSv2 hop 1, IAM role อ่านได้แค่ parameter เดียว |

## รันในเครื่อง (Docker Compose)

```bash
( umask 077; test -f .env || printf 'PG_PASS=%s\n' "$(openssl rand -hex 32)" > .env )
docker compose up -d --build
docker compose run --rm scanner
```

เปิด `http://127.0.0.1:8091` ถ้าสแกน `gitleaks/fake-leaks` จะเจอ 1123 จุด

## รันบน k3s

ลำดับคือ AppArmor → namespace → Secret → workload

```bash
sudo cp k8s/apparmor/leakscan-db /etc/apparmor.d/
sudo apparmor_parser -r /etc/apparmor.d/leakscan-db
kubectl apply -f k8s/namespace.yaml
printf '%s' "$(openssl rand -hex 32)" | kubectl create secret generic leakscan -n leakscan --from-file=PG_PASS=/dev/stdin
read -rsp "Discord webhook: " hook; echo
printf '%s' "$hook" | kubectl create secret generic discord -n leakscan --from-file=webhook=/dev/stdin; unset hook
kubectl create secret tls web-tls -n leakscan --cert=$HOME/secrets/shortlink-tls/tls.crt --key=$HOME/secrets/shortlink-tls/tls.key
kubectl apply -f k8s/db.yaml -f k8s/web.yaml -f k8s/cronjob.yaml -f k8s/networkpolicy.yaml -f k8s/ingress.yaml
```

อยากสแกนเลยไม่รอ 10:00: `kubectl create job scan-now -n leakscan --from=cronjob/scanner`

## ขึ้น AWS (Terraform)

`terraform apply` คำสั่งเดียวได้ EC2 + DNS + HTTPS ครบ เพราะ user_data ติดตั้ง k3s และแอปให้เอง (ใช้เวลาราว 5 นาที)

ต้องเตรียมก่อน: webhook ใน SSM (`/leakscan/discord-webhook`), Cloudflare API token และไฟล์ `infra/terraform.tfvars` (`my_ip`, `cloudflare_zone_id`) ซึ่งไม่ขึ้น Git

```bash
cd infra
export CLOUDFLARE_API_TOKEN="$(cat ~/.config/cloudflare/token)"
terraform init
terraform apply
```

- ค่าเริ่มต้นใช้ cert แบบ **staging** (ไม่เปลือง quota) ถ้าอยากได้กุญแจจริงใช้ `terraform apply -var cert_issuer=prod`
- ทดสอบเสร็จแล้ว `terraform destroy` ทุกครั้ง (DNS record ถูกลบไปด้วย)

## แจ้งเตือน + backup (บน lab01)

- 15:00 cron เช็คว่า scanner สำเร็จภายใน 26 ชม. หรือเปล่า ถ้าไม่ จะแจ้ง Discord
- 15:10 cron backup db (เก็บไว้ 7 วัน) ถ้าพังก็แจ้ง Discord
- ซ้อม restore ลง db ทดสอบแล้ว ตัวเลขตรงกับของจริง

## ผลทดสอบ

| ทดสอบ | ผล |
|---|---|
| เปิด PR ที่มี SQL injection | Semgrep แดง merge ไม่ได้ ✅ |
| web, db ออกอินเทอร์เน็ต | ถูกบล็อก ✅ |
| pod ขอ credential AWS จาก metadata | timeout ✅ |
| IAM role อ่าน parameter อื่น | AccessDenied ✅ |
| cron จริง ตอน scanner ไม่ได้รัน | Discord แจ้ง STALE ✅ |
| restore จาก backup | findings 1123 / scans 16 ตรงกับ db จริง ✅ |
| `terraform apply` จากศูนย์ | ได้เว็บ https เอง และ destroy แล้ว DNS หาย ✅ |

## ปัญหาที่เคยเจอ

| ปัญหา | สาเหตุ → วิธีแก้ |
|---|---|
| CI เขียว แต่ db crash | root อ่านอย่างเดียว Postgres เลยเขียน `/run/postgresql` ไม่ได้ → ใส่ emptyDir |
| CronJob 02:00 ไม่รัน | เครื่อง lab หลับตอนกลางคืน → ย้ายไป 10:00 และเช็คจากข้างนอก |
| cert ค้าง `pending` | NetworkPolicy บล็อก Traefik ไม่ให้ถึง ACME solver → เพิ่ม policy port 8089 |
| user_data พังบางครั้ง (`NoCredentials`) | IAM role ยังไม่พร้อมตอนเครื่องบูต → วนรอก่อน |
| Trivy เจอ 37 HIGH ใน gitleaks | binary build ด้วย Go รุ่นเก่า → build เองจาก source |

