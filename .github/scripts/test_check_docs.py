import unittest

import check_docs

FORK = "https://github.com/FurWolf19/sublinkPlus"
RAW = "https://raw.githubusercontent.com/FurWolf19/sublinkPlus"


class DocumentationChecks(unittest.TestCase):
    def test_fences_and_inline_examples_do_not_produce_links(self):
        text = "`[example](filename.md)`\n> ```bash\n> [example](filename.md)\n> ```\n[actual](guide.md)"
        self.assertEqual(list(check_docs.links_in(check_docs.document_lines(text))), [(5, "guide.md")])

    def test_markdown_anchors_and_duplicates(self):
        text = "# 📚 代理网关\n# 📚 代理网关\n## A + B\n<a id=\"manual\"></a>"
        self.assertEqual(check_docs.anchors_in(check_docs.document_lines(text)), {"-代理网关", "-代理网关-1", "a--b", "manual"})

    def test_github_project_links_and_checkout_links(self):
        self.assertEqual(check_docs.link_target("docs/user/features/foo.md", "../../images/foo.png"),
                         ("docs/images/foo.png", "", False))
        url = f"{RAW}/refs/heads/sublink-plus/docs/README.md"
        self.assertEqual(check_docs.link_target("README.md", url), ("docs/README.md", "", True))
        self.assertEqual(check_docs.link_target("README.md", "https://example.com/docs/README.md"), (None, "", False))

    def test_fork_blob_tree_and_raw_links_are_checked(self):
        cases = {
            f"{FORK}/blob/sublink-plus/LICENSE": "LICENSE",
            f"{FORK}/blob/sublink-plus/docs/README.md": "docs/README.md",
            f"{FORK}/tree/sublink-plus/docs": "docs",
            f"{RAW}/refs/heads/sublink-plus/install.sh": "install.sh",
            f"{RAW}/sublink-plus/uninstall.sh": "uninstall.sh",
        }
        for url, expected in cases.items():
            with self.subTest(url=url):
                self.assertEqual(check_docs.link_target("README.md", url), (expected, "", True))

    def test_fork_repository_matching_ignores_case(self):
        self.assertEqual(
            check_docs.link_target("README.md", "https://github.com/furwolf19/SUBLINKPLUS/blob/sublink-plus/LICENSE"),
            ("LICENSE", "", True),
        )
        self.assertEqual(
            check_docs.link_target("README.md", "https://raw.githubusercontent.com/FurWolf19/SublinkPlus/sublink-plus/install.sh"),
            ("install.sh", "", True),
        )

    def test_fork_links_keep_anchor_fragments(self):
        url = f"{FORK}/blob/sublink-plus/docs/user/features/subscription-share.md#vless-in-surge"
        self.assertEqual(
            check_docs.link_target("README.md", url),
            ("docs/user/features/subscription-share.md", "vless-in-surge", True),
        )

    def test_fork_link_targets_are_resolved_against_the_checkout(self):
        files = check_docs.paths_in_checkout()
        for expected in ("LICENSE", "install.sh", "uninstall.sh", "docs/README.md"):
            with self.subTest(path=expected):
                self.assertIn(expected, files)
        missing, _, remote = check_docs.link_target(
            "README.md", f"{FORK}/blob/sublink-plus/docs/user/features/does-not-exist.md"
        )
        self.assertTrue(remote)
        self.assertNotIn(missing, files)

    def test_fork_anchors_used_by_docs_exist(self):
        links = {
            "docs/user/features/subscription-share.md": (
                "vless-reality-compatibility",
                "vless-in-surge",
                "reverse-proxies-and-http-403-troubleshooting",
            ),
        }
        for document, fragments in links.items():
            text = (check_docs.ROOT / document).read_text(encoding="utf-8")
            anchors = check_docs.anchors_in(check_docs.document_lines(text))
            for fragment in fragments:
                with self.subTest(document=document, fragment=fragment):
                    self.assertIn(fragment, anchors)

    def test_branch_links_accept_sublink_plus_and_reject_unknown_branches(self):
        for branch in ("main", "dev", "master", "sublink-plus"):
            with self.subTest(branch=branch):
                self.assertEqual(
                    check_docs.link_target(
                        "README.md",
                        f"{FORK}/blob/{branch}/docs/README.md",
                    ),
                    ("docs/README.md", "", True),
                )
                self.assertEqual(
                    check_docs.link_target(
                        "README.md",
                        f"{RAW}/refs/heads/{branch}/docs/README.md",
                    ),
                    ("docs/README.md", "", True),
                )
                self.assertEqual(
                    check_docs.link_target(
                        "README.md",
                        f"{RAW}/{branch}/docs/README.md",
                    ),
                    ("docs/README.md", "", True),
                )
        for url in (
            f"{FORK}/blob/feature/docs/README.md",
            f"{RAW}/refs/heads/feature/docs/README.md",
            f"{RAW}/feature/docs/README.md",
        ):
            with self.subTest(url=url):
                self.assertEqual(check_docs.link_target("README.md", url), (None, "", False))

    def test_other_repositories_are_external_and_not_checked(self):
        for url in (
            "https://github.com/ZeroDeng01/sublinkPro/blob/master/README.md",
            "https://github.com/ZeroDeng01/sublinkPro/blob/main/docs/README.md",
            "https://raw.githubusercontent.com/ZeroDeng01/sublinkPro/refs/heads/main/docs/README.md",
            "https://github.com/someone/sublinkPlus/blob/sublink-plus/README.md",
            "https://raw.githubusercontent.com/someone/sublinkPlus/sublink-plus/install.sh",
        ):
            with self.subTest(url=url):
                self.assertEqual(check_docs.link_target("README.md", url), (None, "", False))

    def test_fork_issue_and_release_links_are_not_file_links(self):
        for suffix in ("/issues", "/releases", "/security/advisories", ".git", ""):
            with self.subTest(suffix=suffix):
                self.assertEqual(check_docs.link_target("README.md", FORK + suffix), (None, "", False))

    def test_language_pair_is_required_for_public_docs(self):
        self.assertEqual(check_docs.language_peer("docs/user/README.zh-CN.md"), "docs/user/README.md")
        self.assertIsNone(check_docs.language_peer("skills/sublinkpro/reference/api.md"))
