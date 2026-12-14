import { useState, type FormEvent } from 'react'

export default function CodeEntry({ onCode }: { onCode: (code: string) => void }) {
  const [code, setCode] = useState('')

  function submit(e: FormEvent) {
    e.preventDefault()
    onCode(code)
  }

  return (
    <form onSubmit={submit}>
      <h1>Join a session</h1>
      <label>
        Code from the car screen
        <input value={code} onChange={(e) => setCode(e.target.value)} inputMode="numeric" pattern="\d{6}" required />
      </label>
      <button type="submit">Join</button>
    </form>
  )
}
