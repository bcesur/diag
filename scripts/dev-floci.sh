#!/usr/bin/env bash
# Starts Floci (local AWS emulator) with a Cognito pool and test user alice, then writes .env.
# Floci keeps its data in memory: re-run this script after every Floci restart.
set -euo pipefail
cd "$(dirname "$0")/.."

export AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_DEFAULT_REGION=eu-central-1
export AWS_ENDPOINT_URL=http://localhost:4566

docker rm -f floci >/dev/null 2>&1 || true
docker run -d --name floci -p 4566:4566 \
  -e EXTRA_CORS_ALLOWED_ORIGINS=http://localhost:5173 floci/floci:2.6.0 >/dev/null

for _ in $(seq 60); do curl -sf "$AWS_ENDPOINT_URL/_localstack/health" >/dev/null && break; sleep 1; done
curl -sf "$AWS_ENDPOINT_URL/_localstack/health" >/dev/null || { docker logs floci; echo "Floci did not start" >&2; exit 1; }

POOL=$(aws cognito-idp create-user-pool --pool-name diag-technicians --query UserPool.Id --output text)
CLIENT=$(aws cognito-idp create-user-pool-client --user-pool-id "$POOL" --client-name diag-web \
  --explicit-auth-flows ALLOW_USER_PASSWORD_AUTH ALLOW_REFRESH_TOKEN_AUTH \
  --query UserPoolClient.ClientId --output text)
aws cognito-idp admin-create-user --user-pool-id "$POOL" --username alice --message-action SUPPRESS \
  --user-attributes Name=name,Value="Alice Technician" Name=email,Value=alice@workshop.test Name=email_verified,Value=true >/dev/null
aws cognito-idp admin-set-user-password --user-pool-id "$POOL" --username alice \
  --password 'Diag-Test-2026!' --permanent

ISSUER=$(curl -sf "$AWS_ENDPOINT_URL/$POOL/.well-known/openid-configuration" \
  | python3 -c 'import sys,json;print(json.load(sys.stdin)["issuer"])')

cat > .env <<ENV
AWS_ACCESS_KEY_ID=test
AWS_SECRET_ACCESS_KEY=test
AWS_DEFAULT_REGION=eu-central-1
AWS_ENDPOINT_URL=http://localhost:4566
COGNITO_ISSUER=$ISSUER
COGNITO_CLIENT_ID=$CLIENT
VITE_COGNITO_ENDPOINT=http://localhost:4566/
VITE_COGNITO_CLIENT_ID=$CLIENT
ENV
echo "POOL=$POOL"; echo "CLIENT=$CLIENT"; echo "ISSUER=$ISSUER"
