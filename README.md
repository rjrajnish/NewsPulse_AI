# NewsPulse AI
 
A real-time newsroom assistant. It collects news from many sources, groups articles about
the same story, alerts editors to trends, answers questions with cited sources, and drafts
news briefs for an editor to review.

## What you can do

| Feature | What it gives you |
|---|---|
| Live dashboard | Stories from all your sources, sorted by trending or latest |
| Trend alerts | A live alert when several sources pick up a fast-growing story |
| Search | Finds articles by meaning as well as by exact words |
| Ask the archive | Answers based on your collected news, with numbered sources |
| Drafts | Headlines, a short brief and search-engine fields, ready to edit |
| Fact-check | Compares each claim in a draft with the collected articles |
| Cost control | Daily AI limits per user and a cost report |

## Who uses it

| Role | Can do |
|---|---|
| Editor | Browse stories, search, ask questions, write and fact-check drafts |
| Admin | Everything above, plus manage news sources, users and AI budgets |

## Getting started

You need Windows with Go 1.27 or later and Node.js 18.18 or later (22 is recommended).

1. Open a terminal in the project folder and run:

   ```powershell
   .\run.bat
   ```

   The first run downloads what it needs, so it takes longer. Without your own settings,
   the app starts in demo mode with made-up articles and no real AI.
2. Copy the admin login shown in the terminal. The password appears only once.
3. Open http://localhost:5173 and log in.
4. Press Ctrl+C in the terminal to stop the app.

To use real AI, add your provider's API key and model names to the `.env` file, then start
the app again. Gemini, OpenAI and Claude are supported. Claude needs one of the other two
alongside it for search. Moving from demo mode to real AI needs a fresh database.
Never share or commit the `.env` file.

## How to use it

### Editors

1. **Follow the news.** Open the **Dashboard**. Sort by trending or latest, or filter by
   language. New trend alerts appear on their own.
2. **Read a story.** Click it to see every article in time order, with links to the originals.
3. **Search.** Enter words or a full question. Narrow it by date or language.
4. **Ask.** Type a question under **Ask**. Click a number such as [1] to see the source.
   Follow-up questions work too. If the archive has no good evidence, the app says so.
5. **Write a draft.** Open a story, choose a language and click **Write a draft**. Edit it and
   save. Every save is a new version, so nothing is lost.
6. **Check the claims.** Click **Check claims**. Each one is marked *Supported*,
   *Contradicted* or *No source found*.
7. **Review and publish.** Check the draft yourself, then copy it to your publishing system.
   The app never publishes anything.

### Admins

1. **Add news sources.** Under **Sources**, enter a name, an RSS feed address and a language.
   Stories usually appear within a few minutes.
2. **Watch source health.** A source that keeps failing is marked *Needs attention*.
3. **Add users.** Under **Costs and users**, create an account and choose a role.
4. **Control spending.** Set a daily limit for each user and review the cost report.
   Costs show as $0 until your AI model's prices are set.

### Tips

- Add at least three sources that cover the same topics. Trend alerts need three.
- Ask specific questions with names, places or dates.
- Treat *Supported* as a hint, not proof. Always open the source.

## Architecture

```text
            React + TypeScript
       REST |     SSE |     | WebSocket
            v         v     v
     +--------- Go API service ---------+
     | stories, search, ask, drafts,    |
     | admin, live alerts               |
     +----+-----------+------------+----+
          v           v            v
     PostgreSQL     Redis      LLM layer --> Gemini / OpenAI / Claude
     + pgvector       ^            ^
          ^           |            |
          |           |            |
     +----+-----------+------------+----+
     | Go worker service                |
     | fetch > embed > cluster > trend  |
     +----------------------------------+
```

- The **web app** is what editors and admins see.
- The **API service** answers requests, streams AI answers and sends live alerts.
- The **worker service** collects articles in the background, groups them into stories and
  looks for trends.
- The **LLM layer** can switch to a second AI provider if the first one fails.

The two services share one codebase and can be scaled separately.

## Pros and cons

### Pros

- **Saves time.** One screen replaces checking many news sites by hand.
- **Answers you can verify.** Every answer lists its sources, with links to the originals.
- **Honest about gaps.** It is designed to refuse when the archive has too little evidence.
- **Editors stay in charge.** Drafts are only suggestions, and nothing publishes automatically.
- **Works during AI outages.** Browsing and keyword search keep working.
- **No lock-in.** You can choose between three AI providers.
- **Predictable costs.** Each user has a daily AI limit.
- **English and Hindi.** Both work for sources, search and drafts.

### Cons

- **AI can be wrong.** Answers, drafts and fact-checks all need human review.
- **It only knows your sources.** A fact-check compares a draft with collected articles, not
  with the whole web.
- **Depends on the feed.** Many publishers send only a short summary, which limits the detail
  in answers and drafts.
- **Needs tuning.** Story grouping and refusals depend on the AI model and need adjusting
  with real articles.
- **Running costs.** Real AI providers charge for use, and article text is sent to them.
- **Publisher rights.** You may need permission to use a feed, above all for commercial work.
- **Early version.** It has not been load-tested or run in production yet.
- **Not included.** There is no mobile app, video, social media, automatic publishing or
  self-service password change.

## Common problems

| Problem | What to do |
|---|---|
| The dashboard is empty | Add a source, wait a few minutes and check its status under **Sources** |
| "Not enough information" | Rephrase the question, widen the dates or add more sources |
| Your daily AI budget is used up | Wait until the next day or ask an admin to raise your limit |
| The AI provider is not responding | Try again shortly. Browsing and search still work |
| The app stops while starting | Read the last error in the terminal. It names the setting to fix |

## Responsible use

- Check each publisher's terms before you add its feed.
- Credit and link to the original source.
- Have an editor review everything before it is published.
