data "aws_caller_identity" "current" {

}

data "aws_region" "current" {

}

data "aws_iam_policy_document" "ec2_assume" {
  statement {
    actions = ["sts:AssumeRole"]

    principals {
      type        = "Service"
      identifiers = ["ec2.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "server" {
  name_prefix        = "leakscan-server-"
  assume_role_policy = data.aws_iam_policy_document.ec2_assume.json
}

data "aws_iam_policy_document" "read_webhook" {
  statement {
    actions   = ["ssm:GetParameter"]
    resources = ["arn:aws:ssm:${data.aws_region.current.region}:${data.aws_caller_identity.current.account_id}:parameter/leakscan/discord-webhook"]
  }
}

resource "aws_iam_role_policy" "read_webhook" {
  name   = "read-discord-webhook"
  role   = aws_iam_role.server.id
  policy = data.aws_iam_policy_document.read_webhook.json
}

resource "aws_iam_instance_profile" "server" {
  name_prefix = "leakscan-server-"
  role        = aws_iam_role.server.name
}