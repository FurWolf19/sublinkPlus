import re
import unittest
from unittest.mock import call, patch

import release_notes


PREVIEW = "pre-261124171211"
OLDER_PREVIEW = "pre-261123190000"
FAILED_PREVIEW = "pre-261124171212"
STABLE = "v1.3.1"
EMOJI = re.compile("[\U0001F000-\U0001FAFF\u2600-\u27BF\uFE0F]")
SHA = re.compile(r"\b(?=[0-9a-f]*[a-f])(?=[0-9a-f]*[0-9])[0-9a-f]{7,40}\b", re.IGNORECASE)


def published_release(tag, time, *, draft=False, prerelease=False):
    return {"tag_name": tag, "published_at": f"2026-11-24T{time}:00Z", "draft": draft, "prerelease": prerelease}


class ReleaseNotesTests(unittest.TestCase):
    @patch.object(release_notes, "api")
    @patch.object(release_notes, "git")
    def test_preview_starts_at_stable_release_published_after_older_preview(self, git, api):
        git.side_effect = [
            "\n".join([PREVIEW, OLDER_PREVIEW, FAILED_PREVIEW, STABLE]),
            "\n".join([
                "feat: useful change (4a211cb)",
                "docs: update README",
                "test: add coverage",
                "chore: update tooling",
                "ci: adjust workflow",
                "style: format code",
                "build: tune build",
                "refactor: extract helper",
                "fix(payment): handle timeout 🚀",
                "perf: speed up dashboard",
                "feat: useful change",
                "fix: handle timeout",
                "unconventional change without type",
            ]),
        ]
        api.return_value = [
            published_release(OLDER_PREVIEW, "08:00"),
            published_release("v2.0.0", "14:00"),
            published_release(FAILED_PREVIEW, "13:00", draft=True),
            published_release(PREVIEW, "12:00"),
            published_release(STABLE, "09:00"),
        ]

        title, body = release_notes.release_notes(PREVIEW, preview=True)

        self.assertEqual(git.call_args_list, [
            call("for-each-ref", "--merged=HEAD", "--format=%(refname:strip=2)", "refs/tags"),
            call("log", "--format=%s", f"refs/tags/{STABLE}..HEAD"),
        ])
        self.assertEqual(title, PREVIEW)
        self.assertTrue(body.startswith("## 预发布\n"))
        self.assertIn("## 更新内容", body)
        self.assertIn(f"{STABLE} → {PREVIEW}", body)
        self.assertIn("- useful change", body)
        self.assertEqual(body.count("- useful change"), 1)
        self.assertIn("- handle timeout", body)
        self.assertIn("- speed up dashboard", body)
        for hidden in (
            "feat(", "feat:", "docs:", "test:", "chore:", "ci:", "style:", "build:", "refactor:",
            "update README", "add coverage", "adjust workflow", "extract helper", "unconventional",
            "4a211cb", "useful change (", "🚀",
        ):
            self.assertNotIn(hidden, body)
        self.assertIsNone(EMOJI.search(body))
        self.assertIsNone(SHA.search(body))
        self.assertIn("### Docker 镜像", body)
        self.assertIn("### 发布文件", body)
        self.assertIn(f"njmlp/sublink-plus:{PREVIEW}", body)
        self.assertIn("- `njmlp/sublink-plus:preview`（滚动预发布镜像）", body)
        self.assertNotIn("njmlp/sublink-plus:latest", body)
        self.assertNotIn("zerodeng/sublink-pro", body)
        self.assertNotIn("Actions", body)
        self.assertNotIn("推送日期", body)

    @patch.object(release_notes, "api")
    @patch.object(release_notes, "git", return_value=f"{OLDER_PREVIEW}\n{STABLE}")
    def test_latest_published_release_can_be_a_preview_on_a_later_api_page(self, git, api):
        first_page = [published_release(f"v1.2.{index}", "07:00") for index in range(99)]
        first_page.append(published_release(STABLE, "09:00"))
        api.side_effect = [first_page, [published_release(OLDER_PREVIEW, "10:00")]]

        self.assertEqual(release_notes.previous_published_release(PREVIEW), OLDER_PREVIEW)
        self.assertEqual(api.call_args_list, [
            call("releases?per_page=100&page=1"),
            call("releases?per_page=100&page=2"),
        ])

    @patch.object(release_notes, "api", return_value=[])
    @patch.object(release_notes, "git", side_effect=[STABLE, "feat: first public release"])
    def test_preview_with_no_published_ancestor_lists_entire_history(self, git, api):
        title, body = release_notes.release_notes(PREVIEW, preview=True)
        git.assert_called_with("log", "--format=%s", "HEAD")
        self.assertEqual(title, PREVIEW)
        self.assertIn("## 更新内容", body)
        self.assertIn("- first public release", body)
        self.assertNotIn("feat:", body)
        self.assertIsNone(EMOJI.search(body))
        self.assertIsNone(SHA.search(body))

    @patch.object(release_notes, "git", return_value="\n".join([
        "fix: stable update",
        "perf(api): faster responses",
        "docs: internal notes",
        "chore: bump deps",
        "test: add fixtures",
        "ci: tweak pipeline",
    ]))
    @patch.object(release_notes, "nearest_tag", return_value="v1.3.0")
    def test_stable_notes_include_versioned_and_latest_images(self, nearest, git):
        title, body = release_notes.release_notes("v1.3.1", preview=False)
        nearest.assert_called_once_with("v*", ["v1.3.1"], "HEAD^")
        git.assert_called_once_with("log", "--format=%s", "refs/tags/v1.3.0..HEAD")
        self.assertEqual(title, "Release v1.3.1")
        self.assertIn("## 更新内容 (v1.3.0 → v1.3.1)", body)
        self.assertIn("- stable update", body)
        self.assertIn("- faster responses", body)
        for hidden in ("fix:", "perf(", "docs:", "chore:", "test:", "ci:", "internal notes", "bump deps"):
            self.assertNotIn(hidden, body)
        self.assertIsNone(EMOJI.search(body))
        self.assertIsNone(SHA.search(body))
        self.assertIn("### Docker 镜像", body)
        self.assertIn("### 发布文件", body)
        self.assertIn("njmlp/sublink-plus:v1.3.1", body)
        self.assertIn("njmlp/sublink-plus:latest", body)
        self.assertNotIn("njmlp/sublink-plus:preview", body)
        self.assertNotIn("zerodeng/sublink-pro", body)

    @patch.object(release_notes, "git", return_value="\n".join([
        "docs: update guide",
        "test: cover release script",
        "chore: ignore placeholder",
        "ci: check formatting",
    ]))
    @patch.object(release_notes, "nearest_tag", return_value="v1.3.0")
    def test_stable_notes_fall_back_when_no_user_facing_changes(self, nearest, git):
        title, body = release_notes.release_notes("v1.3.1", preview=False)
        self.assertEqual(title, "Release v1.3.1")
        self.assertIn("本版本包含维护性更新。", body)
        self.assertNotIn("docs:", body)
        self.assertNotIn("test:", body)
        self.assertNotIn("chore:", body)
        self.assertNotIn("ci:", body)
        self.assertNotIn("### 更新内容", body)

    @patch.object(release_notes, "git", return_value="\n".join([
        "fix: 🚀 prevent crash (4a211cb)",
        "perf: reduce latency 0123456789abcdef0",
        "feat: add option",
        "feat: add option",
        "update without conventional prefix",
    ]))
    @patch.object(release_notes, "nearest_tag", return_value=None)
    def test_first_release_sanitizes_and_deduplicates_changes(self, nearest, git):
        title, body = release_notes.release_notes("v1.0.0", preview=False)
        self.assertEqual(title, "Release v1.0.0")
        self.assertIn("## 首次发布", body)
        self.assertIn("- prevent crash", body)
        self.assertIn("- reduce latency", body)
        self.assertIn("- add option", body)
        self.assertEqual(body.count("- add option"), 1)
        self.assertNotIn("4a211cb", body)
        self.assertNotIn("0123456789abcdef0", body)
        self.assertNotIn("🚀", body)
        self.assertNotIn("update without conventional prefix", body)
        self.assertIsNone(EMOJI.search(body))
        self.assertIsNone(SHA.search(body))

    def test_numeric_identifiers_are_preserved_while_hex_shas_are_stripped(self):
        changes = release_notes.user_facing_changes("\n".join([
            "fix: keep ticket 1234567 and date 20260101",
            "fix: keep trailing numeric ticket (1234567)",
            "feat: keep long number 123456789012345678901234567890",
            "perf: keep version v1.2.3 amount 1000000 port 8080",
            "fix: strip short sha 4a211cb and full sha 0123456789abcdef0",
            "perf: strip trailing (abcdef1)",
            "fix: strip uppercase 4A211CB",
        ]))

        self.assertEqual(changes, [
            "- keep ticket 1234567 and date 20260101",
            "- keep trailing numeric ticket (1234567)",
            "- keep long number 123456789012345678901234567890",
            "- keep version v1.2.3 amount 1000000 port 8080",
            "- strip short sha and full sha",
            "- strip trailing",
            "- strip uppercase",
        ])

    @patch.object(release_notes, "api")
    def test_rolling_preview_selects_latest_public_preview_across_unordered_pages(self, api):
        first_page = [published_release(f"v1.2.{index}", "15:00") for index in range(99)]
        first_page.append(published_release(OLDER_PREVIEW, "09:00", prerelease=True))
        api.side_effect = [
            first_page,
            [
                published_release(PREVIEW, "10:00", prerelease=True),
                published_release(FAILED_PREVIEW, "14:00", draft=True, prerelease=True),
                published_release("v2.0.0-rc.1", "13:00", prerelease=True),
                published_release("pre-261124171213", "12:00"),
                {**published_release("pre-261124171214", "11:00", prerelease=True), "published_at": None},
            ],
        ]

        self.assertEqual(release_notes.latest_published_preview(), PREVIEW)
        self.assertEqual(api.call_args_list, [
            call("releases?per_page=100&page=1"),
            call("releases?per_page=100&page=2"),
        ])

    @patch.object(release_notes, "api", return_value=[published_release(STABLE, "09:00")])
    def test_rolling_preview_requires_a_public_preview(self, api):
        self.assertIsNone(release_notes.latest_published_preview())
