import { SignInButton, useAuth, UserButton } from '@clerk/react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { Send } from 'lucide-react'
import { useState } from 'react'

const linkErrors: Record<string, string> = {
  expired: 'This Telegram link expired. Please try again.',
  cancelled: 'Telegram login was cancelled.',
  invalid: 'We couldn’t verify your Telegram account.',
  unavailable: 'No available subscriber. Complete signup in the Telegram bot first, or check whether it’s already linked.',
  conflict: 'This account is already linked.',
  failed: 'Couldn’t connect Telegram. Please try again.',
}

export default function Account() {
  const { isLoaded, isSignedIn, userId, getToken } = useAuth()
  const [notice, setNotice] = useState(() => new URLSearchParams(location.search).get('telegram'))

  async function request(path: string, method: 'GET' | 'POST') {
    const token = await getToken()
    if (!token) throw new Error('Sign in again to continue.')

    const response = await fetch(path, { method, headers: { Authorization: `Bearer ${token}` } })
    if (response.status === 503) throw new Error('Telegram linking isn’t configured yet.')
    if (!response.ok) throw new Error('Couldn’t reach your account. Please try again.')
    return response.json()
  }

  const account = useQuery({
    queryKey: ['me', userId],
    enabled: isSignedIn === true,
    queryFn: (): Promise<{ connected: boolean }> => request('/api/me', 'GET'),
  })

  const connect = useMutation({
    mutationFn: (): Promise<{ url: string }> => request('/api/telegram/connect', 'POST'),
    onSuccess: ({ url }) => location.assign(url),
  })

  if (!isLoaded) return null
  if (!isSignedIn) return <SignInButton mode="modal"><button>Sign in</button></SignInButton>

  const error = connect.error?.message || (notice && linkErrors[notice])

  function dismissError() {
    setNotice(null)
    connect.reset()
    const url = new URL(location.href)
    url.searchParams.delete('telegram')
    history.replaceState(history.state, '', url)
  }

  return <div className="account">
    {account.isError && <button onClick={() => account.refetch()}>Retry account</button>}
    {account.data?.connected && <span><Send /> Telegram connected</span>}
    {account.data && !account.data.connected && (
      <button className="connect" disabled={connect.isPending} onClick={() => connect.mutate()}>
        <Send /> Connect Telegram
      </button>
    )}
    <UserButton />
    {error && <div className="account-error" role="alert">
      {error}
      <button onClick={dismissError}>Dismiss</button>
    </div>}
  </div>
}
