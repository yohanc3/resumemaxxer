import { ArrowRight, FileText } from 'lucide-react'
import './landing.css'

export default function Landing() {
  return <div className="landing">
    <section className="sky">
      <header>
        <a className="brand" href="/welcome"><img src="/marks/resumemaxxer.svg" alt="" />ResumeMaxxer</a>
        <a href="#example">See an example ↓</a>
      </header>
      <div className="pitch">
        <span>Internships &amp; new grad jobs</span>
        <h1>Find your fit.<br /><em>Be ready to apply.</em></h1>
        <p>See how new jobs match your experience and get a resume tailored to each role.</p>
        <a className="launch" href="/#matches">Explore the demo <ArrowRight /></a>
      </div>
      <img className="hills" src="/airmail.svg" alt="" />
    </section>

    <section id="example">
      <div>
        <span>How it works</span>
        <h2>A closer look at<br />a strong match.</h2>
        <p>Upload your resume and pick the roles you want. When a job opens, ResumeMaxxer checks the requirements against your experience.</p>
        <p>Review your matches on the web. Connect Telegram if you want an alert when a match is ready.</p>
      </div>
      <article>
        <span>Example match · Software</span>
        <h3>Backend Engineer</h3>
        <div>Arc · New York, NY · New grad</div>
        <h4>Why it’s a strong match</h4>
        <p>Arc needs Go and PostgreSQL experience. Your payments project used both.</p>
        <h4><FileText /> Tailored resume excerpt</h4>
        <p>Built a Go service that records payment events in PostgreSQL and retries failed transactions.</p>
        <a href="/#matches">View example jobs →</a>
      </article>
    </section>

    <footer>
      <div>Follow me on <a href="https://x.com/yohanc33">X ↗</a> and <a href="https://www.linkedin.com/in/yohanc3/">LinkedIn ↗</a></div>
      <a href="https://yohance.dev">Learn more about me ↗</a>
    </footer>
  </div>
}
