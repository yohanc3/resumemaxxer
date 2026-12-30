# ResumeMaxxer

Telegram Bot that alerts you whenever a new job is posted on Simplify, and tailors your resume to the job description.

Every alert includes:
1. A tailored resume (PDF)
2. Overleaf link to the tailored resume so you can edit it
3. Job posting info such as: company, role, and the link to apply
4. Fit score (Low/Fair/Good/Strong) based on your baseline resume

> [!NOTE]
> This repository is maintained using AI. I coded all of it by hand before launching the MVP, but that is (almost) no longer the case.

## How to get started
1. Ping the Telegram Bot by visitng [https://t.me/resumemaxxerbot](https://t.me/resumemaxxerbot), or search "ResumeMaxxerBot" in Telegram, and click on 
"Start"
2. Follow the prompts: upload baseline resume in PDF and choose your preferences
3. The Bot will let you know you're registered, meaning you will start getting alerts
   from then on.

## How to setup locally 

1. Clone the repository

2. Create a .env file, and fill it out using .env.example.
-  Note that Telegram requires a public HTTPS webhook URL, without a trailing slash. Also note that ideally, you should use a URL-safe password through `openssl rand -hex 32` for your PostgreSQL password.

3. Build & start the containers:
```sh
docker compose up -d
```

### How to monitor the build with Grafana?
1. Go to localhost:3000 (Grafana's entrypoint), then sign up using 'admin' for both user and password fields, and change your password to a secure one.
2. Go to 'Connectors' > 'Data Sources', and click 'Add Data Source' > 'Prometheus'
3. Set the URL to http://prometheus:9090, then click Save & test.

## Purpose
Initially, I wanted to get pinged when internship postings dropped, so I built a tiny script that would do so, through telegram. I thought I'd productionize this a bit, after friends asked to share this. 

At the time, I'd been reading & learning on topics such as durable workflows, fan-out & pull vs push data ingestion, concurrency, observability, retry budgets, dead-letter queues, etc. So, I wanted to work on a project that included all of these.

I wrote most of the code without AI, mainly to learn more about Go and also more deeply understand the concepts mentioned above. I've been using AI to maintain the project since I deployed the MVP (Nov 2026).

## Resume Tailoring

The LLM tailoring your resume is allowed to make only 3 types of modifications:

1. Google's XYZ Formatting: Aligning text to the Google's XYZ structure.
2. Aligning keywords: Adding explicit terms/skills found in the job description
    - **Example: "Kubernetes" where your resume may only have "K8s"**
3. Framing bulletpoints around the job description: Pivot framing of specific experiences to match the role's requirements without lying
    - **Example: "Setup Dockerfile to deploy app." -> "Containerized application to standardize production deployment pipeline."**

## Architecture

The architecture follows 4 main services: 
1. `Observer`: Looks for new jobs postings, and queues up alert jobs for subscribers. 
2. `Job Delegator`: Is in charge of one of the core features: resume creation through an LLM & LaTex compiler.
3. `Job Description Fetcher`: Looks for new job postings in the database with no job description, and will fetch those through a headless browser.
4. `Telegram Bot`: Subscribes new users, and delivering alerts.

<img width="822" height="635" alt="Screenshot" src="https://github.com/user-attachments/assets/b15f18dd-a708-4ecf-b92f-085fd639824a" />
