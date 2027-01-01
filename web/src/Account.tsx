import { useState, type FormEvent } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Send } from 'lucide-react'
import './account.css'

type Account = {
  Username: string
  Alerts: boolean
  Connected: boolean
  Status: string
  SignupID: string
  Preferences: {
    Categories: string[]
    F1Mode: string
    JobType: string
    MinimumMatch: string
  }
}

async function loadAccount(): Promise<Account | null> {
  const res = await fetch('/api/me')
  if (res.status === 401) return null
  if (!res.ok) throw new Error('Could not load your account.')
  return res.json()
}

type Action = { path: string; data?: File | Record<string, unknown> }

async function submit({ path, data }: Action) {
  const file = data instanceof File
  const res = await fetch('/api/' + path, {
    method: 'POST',
    headers: { 'X-ResumeMaxxer': '1', 'Content-Type': file ? 'application/pdf' : 'application/json' },
    body: file ? data : JSON.stringify(data),
  })
  if (!res.ok) throw new Error(await res.text())
  if (path === 'telegram/start') return (await res.json()).url as string
}

const ready = ['awaiting_preferences', 'finished']
const categories = ['Software', 'AI/ML/Data', 'Product', 'Hardware', 'Quant']

export default function Account() {
  const client = useQueryClient()
  const [open, setOpen] = useState(false)
  const [register, setRegister] = useState(false)
  const [link, setLink] = useState('')
  const query = useQuery({
    queryKey: ['me'], queryFn: loadAccount,
    refetchInterval: q => {
      const status = q.state.data?.Status
      return status && status !== 'new' && status !== 'failed' && !ready.includes(status) ? 3000 : false
    },
  })
  const account = query.data
  const action = useMutation({
    mutationFn: submit,
    onSuccess: async (url, { path }) => {
      if (url) setLink(url)
      if (path === 'logout' || path === 'telegram/confirm') setLink('')
      await client.invalidateQueries({ queryKey: ['me'] })
    },
  })

  function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = event.currentTarget
    const fields = new FormData(form)
    const path = form.name
    if (path === 'resume') {
      const file = fields.get('pdf')
      if (file instanceof File) action.mutate({ path, data: file })
    } else if (path === 'preferences') {
      action.mutate({ path, data: { ...Object.fromEntries(fields), Categories: fields.getAll('Categories') } })
    } else {
      action.mutate({ path, data: Object.fromEntries(fields) })
    }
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
          <h3>Telegram</h3>
          {account.Connected ?
            <label><input type="checkbox" checked={account.Alerts}
              onChange={e => action.mutate({ path: 'alerts', data: { Enabled: e.target.checked } })} /> Send job alerts on Telegram</label>
            : <>
              <p>Already using the bot? Connect it before uploading a resume to keep your preferences.</p>
              <button onClick={() => action.mutate({ path: 'telegram/start' })}>{link ? 'Get a new link' : 'Connect Telegram'}</button>
              {link && <form name="telegram/confirm" onSubmit={onSubmit}>
                <a href={link} target="_blank" rel="noreferrer">Open the bot and press Start ↗</a>
                <label>Code from the bot<input name="Code" autoComplete="one-time-code" required /></label>
                <small>The link expires after five minutes. Only enter a code from your own Telegram account.</small>
                <button className="confirm">Connect and enable alerts</button>
              </form>}
            </>}
          <h3>Resume</h3>
          {account.Status === 'failed' && <p role="alert">We couldn’t process your resume. Upload a PDF again to restart.</p>}
          {account.Status !== 'new' && account.Status !== 'failed' && !ready.includes(account.Status) &&
            <p role="status">{account.Status === 'notify_user' ? 'Saving…' : 'Processing your resume…'}</p>}
          <form name="resume" onSubmit={onSubmit}>
            <input aria-label="Resume PDF" name="pdf" type="file" accept="application/pdf" required />
            <small>PDF up to 10 MB. Replacing your resume restarts signup and resets your preferences.</small>
            <button className="confirm">{account.Status === 'new' ? 'Upload resume' : 'Replace and restart'}</button>
          </form>
          {ready.includes(account.Status) && <form name="preferences" key={account.SignupID} onSubmit={onSubmit}>
            <h3>Job preferences</h3>
            <input type="hidden" name="SignupID" value={account.SignupID} />
            {categories.map(c => <label key={c}><input type="checkbox" name="Categories" value={c}
              defaultChecked={account.Preferences.Categories.includes(c)} /> {c}</label>)}
            <label>Role<select name="JobType" defaultValue={account.Preferences.JobType}>
              <option value="internship">Internship</option><option value="new_grad">New grad</option>
            </select></label>
            <label>F-1 eligibility<select name="F1Mode" defaultValue={account.Preferences.F1Mode}>
              <option value="all">All jobs</option><option value="highlight">Highlight eligible jobs</option><option value="only">Eligible jobs only</option>
            </select></label>
            <label>Minimum match<select name="MinimumMatch" defaultValue={account.Preferences.MinimumMatch}>
              {['Low match','Fair match','Good match','Strong match'].map(level => <option key={level}>{level}</option>)}
            </select></label>
            <button className="confirm">Save preferences</button>
          </form>}
          <button onClick={() => action.mutate({ path: 'logout' })}>Sign out</button>
        </>}
      </fieldset>
      {action.isSuccess && action.variables.path === 'preferences' && <p role="status">Preferences saved.</p>}
      {(query.error || action.error) && <p role="alert">{query.error?.message || action.error?.message}</p>}
    </dialog>}
  </div>
}
