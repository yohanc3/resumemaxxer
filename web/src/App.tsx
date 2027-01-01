import Account from './Account'
import { useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  ArrowLeft, ArrowUpRight, Bookmark, BriefcaseBusiness,
  ChevronDown, Clock3, Download, FileText, Inbox,
  MapPin, Send, Star,
} from 'lucide-react'
import { getJobs, stages, updateStage, type Job, type Stage } from './jobs'

const accountsEnabled = import.meta.env.VITE_WEB_ACCOUNTS === 'true'

const pages = [
  { id: 'drops', name: 'New drops', icon: Inbox, includes: () => true },
  { id: 'matches', name: 'Top matches', icon: Star, includes: (job: Job) => ['Strong', 'Good'].includes(job.match) },
  { id: 'saved', name: 'Saved', icon: Bookmark, includes: (job: Job) => job.stage === 'Saved' },
  { id: 'applications', name: 'Applications', icon: BriefcaseBusiness, includes: (job: Job) => !['Saved', 'Untracked'].includes(job.stage) },
]

function currentPage() {
  return pages.find(page => page.id === location.hash.slice(1)) ?? pages[0]
}

const marks: Record<Job['category'], string> = {
  Software: 'software',
  'AI/ML/Data': 'data',
  Product: 'product',
  Hardware: 'hardware',
  Quant: 'quant',
}

function CategoryMark({ category }: { category: Job['category'] }) {
  const mark = marks[category]
  return <span className={`category-mark ${mark}`}>
    <img className="logo" src={`/marks/${mark}.svg`} alt="" />
    {category}
  </span>
}

function Match({ job }: { job: Job }) {
  return <span className="match" data-match={job.match}>
    {job.match}{job.match !== 'Checking fit' && ' match'}
  </span>
}

function JobDetail({ job, onBack }: { job: Job; onBack: () => void }) {
  const client = useQueryClient()
  const mutation = useMutation({
    mutationFn: updateStage,
    onSuccess: jobs => client.setQueryData(['jobs'], jobs),
  })
  const [notice, setNotice] = useState('')
  const changeStage = (stage: Stage) => mutation.mutate({ id: job.id, stage })

  return <article>
    <button className="back" onClick={onBack}><ArrowLeft />Back to list</button>
    <div className="company">
      <CategoryMark category={job.category} />
      <div><strong>{job.company}</strong><small>Added {job.age} ago</small></div>
      <Match job={job} />
    </div>

    <h2>{job.title}</h2>
    <div className="meta"><MapPin />{job.city}<BriefcaseBusiness />{job.type}</div>
    <div className="actions">
      <button className="primary" onClick={() => setNotice('Preview only. Apply will open the original posting.')}>
        Apply <ArrowUpRight />
      </button>
      {job.stage !== 'Untracked' && <label className="picker">
        <select aria-label="Application stage" value={job.stage} disabled={mutation.isPending}
          onChange={e => changeStage(e.target.value as Stage)}>
          {stages.map(stage => <option key={stage}>{stage}</option>)}
        </select>
        <ChevronDown />
      </label>}
      {job.stage === 'Untracked' &&
        <button disabled={mutation.isPending} onClick={() => changeStage('Saved')}>
          <Bookmark /> Save job
        </button>}
    </div>
    {mutation.isError && <p role="alert">Couldn’t update this job. Try again.</p>}

    <h3>About the role</h3>
    <p>{job.description}</p>
    <h3>Requirements</h3>
    <ul>{job.requirements.map(item => <li key={item}>{item}</li>)}</ul>

    <div className="resume">
      <FileText />
      <div><strong>Tailored resume</strong><small>{{
        Ready: 'Ready to download', Tailoring: 'Tailoring resume…',
        'Checking fit': 'Checking fit…', Skipped: 'Below your match preference',
      }[job.resume]}</small></div>
      {job.resume === 'Ready' && <div className="tools">
        <button onClick={() => setNotice('Preview only. No PDF has been generated.')}><Download /> PDF</button>
        <button onClick={() => setNotice('Preview only. Overleaf is not connected.')}>Overleaf <ArrowUpRight /></button>
      </div>}
    </div>
    <small role="status">{notice}</small>
  </article>
}

function InboxView({ jobs, applications }: { jobs: Job[]; applications: boolean }) {
  const [selected, setSelected] = useState<string>()
  const [type, setType] = useState('All roles')
  const visible = jobs.filter(job => type === 'All roles' || job.type === type)
  const active = visible.find(job => job.id === selected) ?? visible[0]

  return <>
    <div className="toolbar">
      <label className="picker">
        <select aria-label="Job type" value={type} onChange={e => { setType(e.target.value); setSelected(undefined) }}>
          <option>All roles</option><option>New grad</option><option>Internship</option>
        </select>
        <ChevronDown />
      </label>
    </div>
    {active ? <div className="split" data-open={selected === active.id}>
      <div className="jobs" aria-label="Job listings">
        {visible.map(job => <button key={job.id} className="row" aria-pressed={job === active}
          onClick={() => setSelected(job.id)}>
          <CategoryMark category={job.category} />
          <span className="summary">
            <strong>{job.title}</strong>
            <small>{job.company} · {job.type}</small>
            {applications ? <small>{job.stage}</small> : <Match job={job} />}
          </span>
          <time>{job.age}</time>
        </button>)}
      </div>
      <JobDetail key={active.id} job={active} onBack={() => setSelected(undefined)} />
    </div> : <p className="empty">No jobs here yet.</p>}
  </>
}

export default function App() {
  const [page, setPage] = useState(currentPage)
  const query = useQuery({ queryKey: ['jobs'], queryFn: getJobs })

  useEffect(() => {
    const navigate = () => setPage(currentPage())
    window.addEventListener('hashchange', navigate)
    return () => window.removeEventListener('hashchange', navigate)
  }, [])

  return <>
    <header>
      <div className="brand"><img src="/marks/resumemaxxer.svg" alt="" />ResumeMaxxer</div>
      {accountsEnabled ? <Account /> : <div className="account"><span><Send /> Telegram connected</span><b>Y</b></div>}
    </header>
    <div className="workspace">
      <nav aria-label="Workspace">
        {pages.map(({ id, name, icon: Icon }) =>
          <a key={id} href={'#' + id} aria-current={page.id === id ? 'page' : undefined}>
            <Icon /><span>{name}</span>
          </a>)}
      </nav>
      <main>
        <div className="heading"><h1>{page.name}</h1><small><Clock3 />{accountsEnabled ? 'Sample jobs' : 'Updated just now'}</small></div>
        {query.isPending && <p>Loading jobs…</p>}
        {query.isError && <p role="alert">Couldn’t load jobs.</p>}
        {query.isSuccess && <InboxView key={page.id} applications={page.id === 'applications'}
          jobs={query.data.filter(page.includes)} />}
      </main>
    </div>
  </>
}
