export const stages = ['Untracked', 'Saved', 'Applied', 'Interview', 'Offer', 'Closed'] as const
export type Stage = typeof stages[number]

export type Job = {
  id: string
  category: 'Software' | 'AI/ML/Data' | 'Product' | 'Hardware' | 'Quant'
  company: string
  title: string
  city: string
  type: 'New grad' | 'Internship'
  match: 'Strong' | 'Good' | 'Fair' | 'Low' | 'Checking fit'
  age: string
  stage: Stage
  resume: 'Ready' | 'Tailoring' | 'Checking fit' | 'Skipped'
  description: string
  requirements: string[]
}

// Mock API. Changes last until the page reloads.
let jobs: Job[] = [
  {
    id: 'arc', category: 'Software', company: 'Arc', title: 'Backend Engineer', city: 'New York, NY',
    type: 'New grad', match: 'Strong', age: '4m', stage: 'Untracked', resume: 'Ready',
    description: 'Join the payments team to build Go services that move money between businesses. You’ll work on reliable APIs, improve our PostgreSQL event pipeline, and help ship new payment features.',
    requirements: ['Experience with Go or another backend language', 'Familiarity with SQL and relational databases', 'Experience building and testing REST APIs'],
  },
  {
    id: 'bloom', category: 'Software', company: 'Bloom', title: 'Software Engineer', city: 'Remote',
    type: 'Internship', match: 'Checking fit', age: '6m', stage: 'Untracked', resume: 'Checking fit',
    description: 'Help small businesses manage their online stores. Build React components and test new checkout experiences with the design team.',
    requirements: ['Experience with TypeScript and React', 'Currently pursuing a degree in computer science'],
  },
  {
    id: 'volt', category: 'Hardware', company: 'Volt', title: 'Hardware Engineer', city: 'Austin, TX',
    type: 'New grad', match: 'Fair', age: '10m', stage: 'Untracked', resume: 'Skipped',
    description: 'Prototype sensor boards and validate their performance on the bench alongside the firmware team.',
    requirements: ['Experience designing PCBs', 'Familiarity with oscilloscopes and logic analyzers'],
  },
  {
    id: 'delta', category: 'Quant', company: 'Delta', title: 'Quant Researcher', city: 'Chicago, IL',
    type: 'Internship', match: 'Fair', age: '15m', stage: 'Untracked', resume: 'Skipped',
    description: 'Test statistical models against historical market data and report results to the research team.',
    requirements: ['Probability and statistics coursework', 'Experience with Python and NumPy'],
  },
  {
    id: 'orbit', category: 'Software', company: 'Orbit', title: 'Platform Engineer', city: 'Seattle, WA',
    type: 'New grad', match: 'Good', age: '18m', stage: 'Saved', resume: 'Tailoring',
    description: 'Build deployment tools for engineering teams and improve observability across our container infrastructure.',
    requirements: ['Linux and container fundamentals', 'Experience scripting in Python'],
  },
  {
    id: 'forma', category: 'Product', company: 'Forma', title: 'Product Engineer', city: 'San Francisco, CA',
    type: 'Internship', match: 'Fair', age: '32m', stage: 'Untracked', resume: 'Skipped',
    description: 'Prototype collaborative design features for the web and help make our editor accessible to keyboard users.',
    requirements: ['React and modern CSS', 'Understanding of web accessibility'],
  },
  {
    id: 'relay', category: 'AI/ML/Data', company: 'Relay', title: 'Data Engineer', city: 'Austin, TX',
    type: 'New grad', match: 'Strong', age: '1h', stage: 'Saved', resume: 'Ready',
    description: 'Design batch processing pipelines for shipment data and build dashboards that help operations teams spot delays.',
    requirements: ['Python and SQL', 'Experience with data modeling and validation'],
  },
  {
    id: 'cove', category: 'Software', company: 'Cove', title: 'iOS Engineer', city: 'Boston, MA',
    type: 'Internship', match: 'Low', age: '2h', stage: 'Untracked', resume: 'Skipped',
    description: 'Build offline access for our travel app and help travelers keep their itineraries in sync across devices.',
    requirements: ['Experience with Swift and UIKit', 'Familiarity with local storage on iOS'],
  },
  {
    id: 'peak', category: 'Software', company: 'Peak', title: 'Cloud Engineer', city: 'Denver, CO',
    type: 'New grad', match: 'Strong', age: '1d', stage: 'Applied', resume: 'Ready',
    description: 'Help service teams migrate workloads to Kubernetes and automate their infrastructure deployments.',
    requirements: ['Kubernetes fundamentals', 'Experience with a cloud provider'],
  },
  {
    id: 'atlas', category: 'AI/ML/Data', company: 'Atlas', title: 'ML Engineer', city: 'Chicago, IL',
    type: 'New grad', match: 'Good', age: '2d', stage: 'Interview', resume: 'Ready',
    description: 'Develop ranking models that help shoppers find relevant products across our marketplace.',
    requirements: ['Python and PyTorch', 'Experience evaluating recommendation systems'],
  },
]

export async function getJobs() {
  return jobs
}

export async function updateStage({ id, stage }: { id: string; stage: Stage }) {
  jobs = jobs.map(job => job.id === id ? { ...job, stage } : job)
  return jobs
}
