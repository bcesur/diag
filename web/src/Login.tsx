import { useState, type FormEvent } from 'react'
import { signIn } from './cognito'

export default function Login({ onToken }: { onToken: (token: string) => void }) {
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')

  async function submit(e: FormEvent) {
    e.preventDefault()
    setError('')
    try {
      onToken(
        await signIn(
          import.meta.env.VITE_COGNITO_ENDPOINT,
          import.meta.env.VITE_COGNITO_CLIENT_ID,
          username,
          password,
        ),
      )
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Sign-in failed.')
    }
  }

  return (
    <form className="card auth" onSubmit={submit}>
      <div>
        <h1>Sign in</h1>
        <p className="lead">Sign in to join a car's remote session.</p>
      </div>
      {error && <p role="alert">{error}</p>}
      <label>
        Username
        <input name="username" value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" required />
      </label>
      <label>
        Password
        <input name="password" type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" required />
      </label>
      <button type="submit">Sign in</button>
    </form>
  )
}
