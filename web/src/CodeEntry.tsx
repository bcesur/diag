import { useState, type FormEvent } from 'react'

export default function CodeEntry({ onCode }: { onCode: (code: string) => void }) {
  const [code, setCode] = useState('')

  function submit(e: FormEvent) {
    e.preventDefault()
    onCode(code)
  }

  return (
    <form className="card auth" onSubmit={submit}>
      <div>
        <h1>Join a session</h1>
        <p className="lead">Ask the owner for the 6-digit code on the car screen. It works once and expires after 10 minutes.</p>
      </div>
      <label>
        Code from the car screen
        <input name="code" value={code} onChange={(e) => setCode(e.target.value)} inputMode="numeric" pattern="\d{6}" className="code-input" required />
      </label>
      <button type="submit">Join</button>
    </form>
  )
}
