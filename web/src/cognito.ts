export async function signIn(
  endpoint: string,
  clientId: string,
  username: string,
  password: string,
): Promise<string> {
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
  const body = await res.json()
  if (!res.ok) throw new Error(body.message)
  if (body.ChallengeName) throw new Error("Sign-in needs a step this PoC doesn't support")
  return body.AuthenticationResult.IdToken
}
