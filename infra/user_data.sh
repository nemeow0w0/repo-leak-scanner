#!/bin/bash
set -euo pipefail

# install k3s
curl -sfL https://get.k3s.io | INSTALL_K3S_VERSION="v1.37.2+k3s1" sh -

# kubeconfig for ubuntu
mkdir -p /home/ubuntu/.kube
cp /etc/rancher/k3s/k3s.yaml /home/ubuntu/.kube/config
chown -R ubuntu:ubuntu /home/ubuntu/.kube
chmod 600 /home/ubuntu/.kube/config
echo "export KUBECONFIG=/home/ubuntu/.kube/config" >> /home/ubuntu/.bashrc

# clone repo
git clone https://github.com/nemeow0w0/repo-leak-scanner.git /opt/repo-leak-scanner
cd /opt/repo-leak-scanner

# AppArmor
cp k8s/apparmor/leakscan-db /etc/apparmor.d/leakscan-db
apparmor_parser -r /etc/apparmor.d/leakscan-db

# wait for k3s
until kubectl get nodes 2>/dev/null | grep ' Ready' >/dev/null; do sleep 5; done

# namespace + secret
kubectl apply -f k8s/namespace.yaml
printf '%s' "$(openssl rand -hex 32)" | kubectl create secret generic leakscan -n leakscan --from-file=PG_PASS=/dev/stdin

#  Install AWS CLI
snap install aws-cli --classic

# wait for IAM role
for _ in $(seq 1 30); do
  /snap/bin/aws sts get-caller-identity --region ap-southeast-1 >/dev/null 2>&1 && break
  sleep 10
done

/snap/bin/aws ssm get-parameter --region ap-southeast-1 --name /leakscan/discord-webhook --with-decryption --query Parameter.Value --output text | tr -d '\n' | kubectl create secret generic discord -n leakscan --from-file=webhook=/dev/stdin

# apply workloads
kubectl apply -f k8s/db.yaml
kubectl apply -f k8s/web.yaml
kubectl apply -f k8s/cronjob.yaml
kubectl apply -f k8s/networkpolicy.yaml

# cert-manager: pinned version + checksum
curl -fsSLo /tmp/cert-manager.yaml https://github.com/cert-manager/cert-manager/releases/download/v1.22.0/cert-manager.yaml
echo "31988d40b809e2a07393c3fbcb954601bc262fb50e2c6bfb394f8acf57a348fd  /tmp/cert-manager.yaml" | sha256sum -c -
kubectl apply -f /tmp/cert-manager.yaml
kubectl wait --for=condition=Available deployment --all -n cert-manager --timeout=300s

# wait for cert-manager webhook, then issuers
for _ in $(seq 1 30); do
  kubectl apply --dry-run=server -f k8s/aws/cluster-issuer.yaml >/dev/null 2>&1 && break
  sleep 10
done
kubectl apply -f k8s/aws/cluster-issuer.yaml

# https: let traefik reach the acme solver, then ingress with the chosen issuer
kubectl apply -f k8s/aws/networkpolicy-acme.yaml
# shellcheck disable=SC2154 # cert_issuer is filled in by terraform templatefile
sed "s/letsencrypt-[a-z]*/letsencrypt-${cert_issuer}/" k8s/aws/ingress.yaml | kubectl apply -f -

echo "leakscan bootstrap done"
