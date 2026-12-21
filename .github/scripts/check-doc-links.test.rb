require "fileutils"
require "minitest/autorun"
require "open3"
require "rbconfig"
require "tmpdir"

require_relative "check-doc-links"

ROOT = File.expand_path("../..", __dir__)
CHECKER = File.join(__dir__, "check-doc-links.rb")

class CheckDocLinksTest < Minitest::Test
  def test_github_slug_rules_and_duplicate_headings
    assert_equal ["hello-world"], ids("# Hello, World!")
    assert_equal ["applyresult"], ids("# apply.Result")
    assert_equal ["v140"], ids("# v1.4.0")
    assert_equal ["foo--bar"], ids("# foo & bar")
    assert_equal ["foo_bar"], ids("# foo_bar")
    assert_equal ["italic"], ids("# _italic_")
    assert_equal ["bold"], ids("# __bold__")
    assert_equal ["code"], ids("# `code`")
    assert_equal ["see-the-guide"], ids("# See [the guide](guide.md)")
    assert_equal ["configorganizationyaml-schema"], ids("# `config/organization.yaml` Schema")
    assert_equal ["hello-"], ids("# Hello 👋")
    assert_equal ["hello"], ids("# Hello👋")
    assert_equal ["café"], ids("# Café")
    assert_equal ["title"], ids("## Title ##")
    assert_equal ["intro", "intro-1"], ids("# Intro\n\n# Intro\n")
    assert_equal ["foo", "foo-1", "foo-2"], ids("# foo\n# foo 1\n# foo\n")
    assert_equal ["real"], ids("```md\n# Fake\n```\n# Real\n")
    assert_equal ["real"], ids("paragraph\n\n    # Fake\n\n# Real\n")
  end

  def test_reports_missing_file_with_location
    with_fixture do |dir|
      write(dir, "README.md", "[missing](nope.md)\n")

      assert_equal ["README.md:1: missing file: nope.md"], DocsLinkChecker.violations(dir)
    end
  end

  def test_reports_missing_same_file_and_cross_file_anchors
    with_fixture do |dir|
      write(dir, "README.md", "# Title\n\n[x](#missing)\n[y](other.md#missing)\n")
      write(dir, "other.md", "# Other\n")

      assert_equal [
        "README.md:3: missing heading anchor: #missing",
        "README.md:4: missing heading anchor: other.md#missing"
      ], DocsLinkChecker.violations(dir)
    end
  end

  def test_accepts_valid_files_images_anchors_and_encoding
    with_fixture do |dir|
      write(dir, "README.md", <<~MD)
        # Title

        [self](#title)
        [child](docs/page.md#section)
        [second](docs/page.md#section-1)
        [encoded anchor](docs/page.md#caf%C3%A9)
        [page](docs/page.md)
        ![pic](docs/pic.png)
        [root](/docs/page.md)
        [space](docs/my%20file.md)
        [angle](<docs/my file.md>)
        [line](docs/pic.png#L10)
        [defined][ok]
        [external](https://example.com/not-checked)

        [ok]: docs/page.md
      MD
      write(dir, "docs/page.md", <<~MD)
        # Section

        # Café

        [back](../README.md#title)

        # Section
      MD
      write(dir, "docs/my file.md", "# Named\n")
      write(dir, "docs/pic.png", "png")

      assert_empty DocsLinkChecker.violations(dir)
    end
  end

  def test_ignores_fenced_indented_and_inline_code
    with_fixture do |dir|
      write(dir, "README.md", <<~MD)
        [bad heading](#fake)
        [good](#real)

        ```md
        [nope](missing.md)
        # Fake
        ```

        ~~~
        [also](missing.md)
        ~~~

        paragraph

            [indented](missing.md)

        # Real

        See `[still](missing.md)` and [again](missing-after.md).
      MD
      write(dir, "ok.md", "# Unused\n")

      assert_equal [
        "README.md:1: missing heading anchor: #fake",
        "README.md:19: missing file: missing-after.md"
      ], DocsLinkChecker.violations(dir)
    end
  end

  def test_checks_list_continuations_and_ignores_list_code_blocks
    with_fixture do |dir|
      write(dir, "README.md", <<~MD)
        - item

            [kept](missing.md)

        - item

              [ignored](missing.md)
      MD

      assert_equal ["README.md:3: missing file: missing.md"], DocsLinkChecker.violations(dir)
    end
  end

  def test_rejects_links_that_escape_the_repository_and_bad_encoding
    with_fixture do |dir|
      write(dir, "docs/a.md", "[out](../../outside.md)\n[bad](file.md#%ZZ)\n")

      assert_equal [
        "docs/a.md:1: link escapes repository: ../../outside.md",
        "docs/a.md:2: invalid link encoding: file.md#%ZZ"
      ], DocsLinkChecker.violations(dir)
    end
  end

  def test_cli_reports_the_target_and_exits_nonzero
    with_fixture do |dir|
      write(dir, "README.md", "[missing](nope.md)\n")
      stdout, stderr, status = Open3.capture3(RbConfig.ruby, CHECKER, dir)

      refute_predicate status, :success?
      assert_empty stdout
      assert_includes stderr, "README.md:1: missing file: nope.md"
    end
  end

  def test_ignores_blockquoted_fences_list_fences_and_multiline_comments
    with_fixture do |dir|
      write(dir, "README.md", <<~MD)
        > ```markdown
        > [quoted](missing-quote.md)
        > ```

        [after quote](missing-after-quote.md)

        - item
          - nested

            ```markdown
            [listed](missing-list.md)
            ```

            [after list](missing-after-list.md)

        <!--
        [commented](missing-comment.md)
        -->

        [after comment](missing-after-comment.md)
      MD

      assert_equal [
        "README.md:5: missing file: missing-after-quote.md",
        "README.md:14: missing file: missing-after-list.md",
        "README.md:20: missing file: missing-after-comment.md"
      ], DocsLinkChecker.violations(dir)
    end
  end

  def test_unclosed_comment_markers_inside_code_do_not_hide_later_links
    with_fixture do |dir|
      write(dir, "README.md", <<~MD)
        ```html
        <!--
        ```

        [after fence](missing-after-fence.md)

        # After fence

        paragraph

            <!--
            [hidden](missing-indented.md)

        [after indent](missing-after-indent.md)

        [heading](#after-fence)
      MD

      assert_equal [
        "README.md:5: missing file: missing-after-fence.md",
        "README.md:14: missing file: missing-after-indent.md"
      ], DocsLinkChecker.violations(dir)
      assert_includes DocsLinkChecker.heading_ids(File.read(File.join(dir, "README.md"))), "after-fence"
    end
  end

  def test_repository_documentation_passes
    stdout, stderr, status = Open3.capture3(RbConfig.ruby, CHECKER, chdir: ROOT)

    assert_predicate status, :success?, "#{stdout}#{stderr}"
    assert_empty stderr
  end

  def ids(markdown)
    DocsLinkChecker.heading_ids(markdown)
  end

  def with_fixture
    Dir.mktmpdir("doc-links-") { |dir| yield dir }
  end

  def write(dir, path, body)
    full = File.join(dir, path)
    FileUtils.mkdir_p(File.dirname(full))
    File.write(full, body)
  end
end
