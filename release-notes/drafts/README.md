# Draft releases

Run the Build workflow by hand with a version and "draft" ticked: it builds everything and makes a draft release
from `drafts/<version>.md`. Nothing is announced and the wiki isn't touched.

To publish it:

1. Move `drafts/<version>.md` to `release-notes/<version>.md` and push (the build sees the release exists and only checks).
2. `gh release edit v<version> --draft=false --latest --discussion-category Announcements`
3. `gh workflow run wiki-release-notes.yml` and `gh workflow run docker-publish.yml`
