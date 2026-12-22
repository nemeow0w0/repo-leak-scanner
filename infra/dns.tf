variable "cloudflare_zone_id" {
  type = string
}

variable "domain" {
  type    = string
  default = "nemeow.click"
}

resource "cloudflare_dns_record" "leakscan" {
  zone_id = var.cloudflare_zone_id
  name    = "leakscan.${var.domain}"
  type    = "A"
  content = aws_instance.server.public_ip
  ttl     = 60
  proxied = false
}

output "url" {
  value = "https://leakscan.${var.domain}"
}
