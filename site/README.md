# Overview site (GitHub Pages)

The public overview of FleetWarden at
<https://rhisijmuiden.github.io/fleetwarden/> (Dutch: `/nl/`), in the Pulse
theme. Plain HTML and CSS, no build tools or external requests: fonts and
screenshots are in `assets/`.

- All text (features, latest changes, roadmap) is in `build.py`, in English and
  Dutch. Edit it, run `python3 site/build.py` and commit the generated
  `index.html` and `nl/index.html`.
- Screenshots are WebP, 1600 px wide, in `assets/img/`. A file named
  `name-en.webp` / `name-nl.webp` is used per language, otherwise `name.webp`.
- `.github/workflows/pages.yml` publishes the folder on every push to `test` or
  `main` that touches `site/`, and checks the HTML matches `build.py`.

One-time setup in the repository: **Settings > Pages > Build and deployment >
Source: GitHub Actions**. To publish from `test` as well, add `test` under
**Settings > Environments > github-pages > Deployment branches and tags**.
