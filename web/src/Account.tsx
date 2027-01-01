import { useState, type FormEvent } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Send } from 'lucide-react'
import './account.css'

type Account = { Username: string; Connected: boolean; Bot: string }

async function loadAccount(): Promise<Account | null> {
  const res = await fetch('/api/me')
  if (res.status === 401) return null
  if (!res.ok) throw new Error('Could not load your account.')
  return res.json()
}

type Action = { path: string; data?: Record<string, unknown> }

async function submit({ path, data }: Action) {
  const res = await fetch('/api/' + path, {
    method: 'POST',
    headers: { 'X-ResumeMaxxer': '1', 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
  })
  if (!res.ok) throw new Error(await res.text())
}

export default function Account() {
  const client = useQueryClient()
  const [open, setOpen] = useState(false)
  const [register, setRegister] = useState(false)
  const query = useQuery({ queryKey: ['me'], queryFn: loadAccount })
  const account = query.data
  const action = useMutation({
    mutationFn: submit,
    onSuccess: () => client.invalidateQueries({ queryKey: ['me'] }),
  })

  function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = event.currentTarget
    action.mutate({ path: form.name, data: Object.fromEntries(new FormData(form)) })
  }

  return <div className="account-menu">
    <button onClick={() => setOpen(true)} aria-expanded={open}>
      {account?.Connected && <Send />}{account?.Username || 'Sign in'}
    </button>
    {open && <dialog ref={node => { if (node && !node.open) node.showModal() }}
      aria-label="Account" onClose={() => { setOpen(false); action.reset() }}>
      <div className="line"><h2>{account?.Username || (register ? 'Create account' : 'Sign in')}</h2>
        <button onClick={() => setOpen(false)}>Close</button></div>
      <fieldset disabled={action.isPending}>
        {query.isPending && 'Loading…'}
        {account === null && <>
          <form name={register ? 'register' : 'login'} onSubmit={onSubmit}>
            <label>Username<input name="Username" autoComplete="username" required pattern="[a-zA-Z0-9_]{3,32}" /></label>
            <label>Password<input name="Password" type="password" required minLength={12}
              autoComplete={register ? 'new-password' : 'current-password'} /></label>
            <small>Use 3–32 letters, numbers or underscores for your username and at least 12 characters for your password.</small>
            <button className="confirm">{register ? 'Create account' : 'Sign in'}</button>
          </form>
          <button onClick={() => { setRegister(!register); action.reset() }}>{register ? 'Already registered? Sign in' : 'Create account'}</button>
        </>}
        {account && <>
          {account.Connected ? <p>Telegram connected</p> :
            <form name="telegram/confirm" onSubmit={onSubmit}>
              <a href={`https://t.me/${account.Bot}?start=link`} target="_blank" rel="noreferrer">Open Telegram and press Start ↗</a>
              <small>New to the bot? Send your resume there first, then reopen this link.</small>
              <label>Code from Telegram<input name="Code" autoComplete="one-time-code" required /></label>
              <small>The code expires in five minutes.</small>
              <button className="confirm">Connect Telegram</button>
            </form>}
          <button onClick={() => action.mutate({ path: 'logout' })}>Sign out</button>
        </>}
      </fieldset>
      {(query.error || action.error) && <p role="alert">{query.error?.message || action.error?.message}</p>}
    </dialog>}
  </div>
}
