export async function signIn(
  endpoint: string,
  clientId: string,
  username: string,
  password: string,
): Promise<string> {
  if (!endpoint || !clientId) {
    throw new Error('Cognito is not configured. Run scripts/dev-floci.sh and restart the web dev server.')
  }
  const res = await fetch(endpoint, {
    method: 'POST',
    headers: {
      'content-type': 'application/x-amz-json-1.1',
      'x-amz-target': 'AWSCognitoIdentityProviderService.InitiateAuth',
    },
    body: JSON.stringify({
      AuthFlow: 'USER_PASSWORD_AUTH',
      ClientId: clientId,
      AuthParameters: { USERNAME: username, PASSWORD: password },
    }),
  })
  const body = await res.json().catch(() => null)
  if (!res.ok) throw new Error(body?.message || body?.Message || `Sign-in failed (${res.status})`)
  if (!body) throw new Error('Unexpected response from Cognito.')
  if (body.ChallengeName) throw new Error("Sign-in needs a step this PoC doesn't support")
  return body.AuthenticationResult.IdToken
}
