import { useState } from 'react'
import CodeEntry from './CodeEntry'
import Login from './Login'
import SessionView from './SessionView'

function App() {
  const [token, setToken] = useState<string>() // in memory only
  const [code, setCode] = useState<string>()

  if (!token) return <Login onToken={setToken} />
  if (!code) return <CodeEntry onCode={setCode} />
  return (
    <SessionView
      token={token}
      code={code}
      onAnother={() => setCode(undefined)}
      onSignIn={() => {
        setToken(undefined)
        setCode(undefined)
      }}
    />
  )
}

export default App
