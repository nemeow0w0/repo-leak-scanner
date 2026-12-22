terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.23"
    }

    cloudflare = {
      source  = "cloudflare/cloudflare"
      version = "~> 5.30"
    }
  }
}

provider "aws" {
  region = "ap-southeast-1"

  default_tags {
    tags = {
      Project   = "repo-leak-scanner"
      ManagedBy = "terraform"
    }
  }
}

variable "cert_issuer" {
  type    = string
  default = "staging"
  validation {
    condition     = contains(["staging", "prod"], var.cert_issuer)
    error_message = "cert_issuer must be staging or prod."
  }
}

variable "my_ip" {
  description = "My public IP in CIDR form, e.g. 1.2.3.4/32"
  type        = string
}

resource "aws_security_group" "web" {
  name        = "leakscan-web"
  description = "Allow SSH, HTTP, HTTPS"
}

resource "aws_vpc_security_group_ingress_rule" "ssh" {
  security_group_id = aws_security_group.web.id
  description       = "SSH"
  from_port         = 22
  to_port           = 22
  ip_protocol       = "tcp"
  cidr_ipv4         = var.my_ip
}

resource "aws_vpc_security_group_ingress_rule" "http" {
  security_group_id = aws_security_group.web.id
  description       = "HTTP"
  from_port         = 80
  to_port           = 80
  ip_protocol       = "tcp"
  cidr_ipv4         = "0.0.0.0/0"
}

resource "aws_vpc_security_group_ingress_rule" "https" {
  security_group_id = aws_security_group.web.id
  description       = "HTTPS"
  from_port         = 443
  to_port           = 443
  ip_protocol       = "tcp"
  cidr_ipv4         = "0.0.0.0/0"
}

resource "aws_vpc_security_group_egress_rule" "all_out" {
  security_group_id = aws_security_group.web.id
  ip_protocol       = "-1"
  cidr_ipv4         = "0.0.0.0/0"

}

data "aws_ami" "ubuntu" {
  most_recent = true
  owners      = ["099720109477"]

  filter {
    name   = "name"
    values = ["ubuntu/images/hvm-ssd-gp3/ubuntu-resolute-26.04-amd64-server-*"]
  }
}

resource "aws_key_pair" "lab" {
  key_name   = "leakscan"
  public_key = file("~/.ssh/aws-lab.pub")
}


resource "aws_instance" "server" {
  ami                         = data.aws_ami.ubuntu.id
  instance_type               = "t3.small"
  key_name                    = aws_key_pair.lab.key_name
  vpc_security_group_ids      = [aws_security_group.web.id]
  user_data                   = templatefile("${path.module}/user_data.sh", { cert_issuer = var.cert_issuer })
  user_data_replace_on_change = true
  iam_instance_profile        = aws_iam_instance_profile.server.name

  root_block_device {
    volume_size = 20
    volume_type = "gp3"
    encrypted   = true
  }

  metadata_options {
    http_tokens                 = "required"
    http_put_response_hop_limit = 1
  }

  credit_specification {
    cpu_credits = "standard"
  }

  tags = {
    Name = "leakscan"
  }
}

output "public_ip" {
  value = aws_instance.server.public_ip
}