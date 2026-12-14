import { afterEach, expect, test, vi } from 'vitest'
import { signIn } from './cognito'

afterEach(() => vi.unstubAllGlobals())

test('sends InitiateAuth and returns the ID token', async () => {
  const fetchMock = vi.fn().mockResolvedValue(
    new Response(JSON.stringify({ AuthenticationResult: { IdToken: 'id-token-value' } }), { status: 200 }),
  )
  vi.stubGlobal('fetch', fetchMock)

  await expect(signIn('http://cognito', 'client1', 'alice', 'pw')).resolves.toBe('id-token-value')

  const [url, init] = fetchMock.mock.calls[0]
  expect(url).toBe('http://cognito')
  expect(init.method).toBe('POST')
  expect(init.headers).toEqual({
    'content-type': 'application/x-amz-json-1.1',
    'x-amz-target': 'AWSCognitoIdentityProviderService.InitiateAuth',
  })
  expect(JSON.parse(init.body)).toEqual({
    AuthFlow: 'USER_PASSWORD_AUTH',
    ClientId: 'client1',
    AuthParameters: { USERNAME: 'alice', PASSWORD: 'pw' },
  })
})

test('rejects with the Cognito message on 400', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn().mockResolvedValue(
      new Response(
        JSON.stringify({ __type: 'NotAuthorizedException', message: 'Incorrect username or password.' }),
        { status: 400 },
      ),
    ),
  )
  await expect(signIn('http://cognito', 'c', 'alice', 'bad')).rejects.toThrow('Incorrect username or password.')
})
