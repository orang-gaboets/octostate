#!/usr/bin/env ruby

require "open3"

# Offline checker for relative file links and GitHub heading anchors.
# External http(s) URLs are ignored here; see check-external-doc-links.rb.
module DocsLinkChecker
  LINE_ANCHOR = /\AL\d+(?:-L\d+)?\z/
  LIST_MARKER = /\A( *)([-+*]|\d{1,9}[.)])( +)/
  SCHEME = /\A[A-Za-z][A-Za-z0-9+.-]*:/

  def self.run(argv = ARGV)
    root = argv.fetch(0, Dir.pwd)
    unless File.directory?(root)
      warn "not a directory: #{root}"
      return 2
    end

    found = violations(root)
    found.each { |violation| warn violation }
    found.empty? ? 0 : 1
  end

  def self.violations(root)
    root = File.expand_path(root)
    errors = []
    texts = {}
    heading_cache = {}
    markdown_files(root).each do |path|
      relative = relative_path(path, root)
      text = read_utf8(path)
      if text.nil?
        errors << format(relative, 1, "invalid file encoding", relative)
        next
      end
      texts[path] = text
      each_prose_line(text) do |line, prose|
        destinations_on_line(prose).each do |dest|
          check_destination(root, path, relative, line, dest, texts, heading_cache, errors)
        end
      end
    end
    errors.sort_by { |file, line, reason, target| [file, line, reason, target] }
          .map { |file, line, reason, target| format(file, line, reason, target) }
  end

  def self.each_destination(root)
    root = File.expand_path(root)
    markdown_files(root).each do |path|
      text = read_utf8(path)
      next if text.nil?

      each_prose_line(text) do |line, prose|
        destinations_on_line(prose).each do |dest|
          yield path, line, dest
        end
      end
    end
  end

  def self.markdown_files(root)
    stdout, status = Open3.capture2(
      "git", "-C", root, "ls-files", "-z", "--",
      "README.md", "CONTRIBUTING.md", "AGENTS.md", "docs",
      err: File::NULL
    )
    if status.success?
      return stdout.split("\0").filter_map { |path|
        next if path.empty? || !path.end_with?(".md")

        File.join(root, path)
      }.sort
    end

    names = %w[README.md CONTRIBUTING.md AGENTS.md].filter_map { |name|
      path = File.join(root, name)
      path if File.file?(path)
    }
    names.concat(Dir.glob(File.join(root, "docs", "**", "*.md"))).uniq.sort
  end

  def self.relative_path(path, root)
    absolute = File.expand_path(path)
    base = File.expand_path(root)
    return "." if absolute == base
    return absolute[(base.length + 1)..] if absolute.start_with?(base + "/")

    absolute
  end

  def self.heading_ids(text)
    occurrences = {}
    ids = []
    each_prose_line(text) do |_line, line|
      plain = visible_heading(line)
      next if plain.nil?

      result = slug(plain)
      original = result
      while occurrences.key?(result)
        occurrences[original] += 1
        result = "#{original}-#{occurrences[original]}"
      end
      occurrences[result] = 0
      ids << result
    end
    ids
  end

  def self.slug(value)
    value.to_s.downcase.gsub(/[^\p{L}\p{M}\p{N}\p{Pc} -]/u, "").gsub(" ", "-")
  end

  def self.each_prose_line(text)
    in_fence = false
    fence_char = nil
    fence_len = 0
    fence_indent = 0
    prev_blank = true
    in_code = false
    in_comment = false
    list_content = nil

    text.each_line.with_index(1) do |raw, line_no|
      structure = strip_blockquote(raw.chomp)
      container = list_content || 0

      if in_fence
        in_fence = false if fence_close?(structure, fence_char, fence_len, fence_indent)
        prev_blank = structure.strip.empty?
        next
      end

      if in_comment
        structure, in_comment = strip_html_comment(structure, true)
        next if structure.strip.empty?
      end

      opened = fence_open(structure, container)
      if opened
        in_fence = true
        in_code = false
        fence_char, fence_len, fence_indent = opened
        prev_blank = false
        next
      end

      if structure.strip.empty?
        prev_blank = true
        next
      end

      indent = leading_indent(structure)
      code_at = list_content.nil? ? 4 : list_content + 4
      if (in_code || prev_blank) && indent >= code_at
        in_code = true
        prev_blank = false
        next
      end
      in_code = false

      structure, in_comment = strip_html_comment(structure, false)
      if structure.strip.empty?
        prev_blank = !in_comment
        next
      end

      item_content = list_item_content_indent(structure)
      nested = list_content && indent >= list_content && indent < list_content + 4
      if item_content && (indent <= container + 3 || nested)
        list_content = item_content
        prev_blank = false
        yield line_no, structure
        next
      end

      list_content = nil if list_content && indent < list_content
      prev_blank = false
      yield line_no, structure
    end
  end

  def self.destinations_on_line(line)
    masked = mask_inline_code(line).gsub(/<!--.*?-->/, "")
    if (match = /\A {0,3}\[[^\]\n]+\]:[ \t]+(\S.*)\z/.match(masked))
      dest = definition_destination(match[1])
      return dest.nil? ? [] : [dest]
    end

    dests = []
    scan_inline_destinations(masked, dests)
    scan_html_destinations(masked, dests)
    scan_autolinks(masked, dests)
    dests.compact.uniq
  end

  def self.visible_heading(line)
    match = /\A {0,3}\#{1,6}[ \t]+(.*)\z/.match(line)
    return nil unless match

    visible_text(match[1].sub(/[ \t]+#+\z/, "").strip)
  end

  def self.visible_text(text)
    working, spans = extract_code_spans(text)
    working = working.gsub(/<!--.*?-->/, "")
    working = working.gsub(/<((?:https?|mailto):[^>\s]+)>/i, '\1')
    working = working.gsub(/<[^>]*>/, "")
    working = decode_entities(working)
    working = working.gsub(/!\[([^\]]*)\]\([^)]*\)/, '\1')
    working = working.gsub(/!\[([^\]]*)\]\[[^\]]*\]/, '\1')
    working = working.gsub(/\[([^\]]*)\]\([^)]*\)/, '\1')
    working = working.gsub(/\[([^\]]*)\]\[[^\]]*\]/, '\1')
    working = strip_emphasis(working)
    working.gsub(/\u0000(\d+)\u0000/) { spans[Regexp.last_match(1).to_i] }
  end

  def self.check_destination(root, source, relative, line, dest, texts, heading_cache, errors)
    shown = dest.empty? ? "<empty>" : dest
    if dest.empty?
      errors << [relative, line, "missing file", shown]
      return
    end
    return if dest.match?(SCHEME) || dest.start_with?("//")

    path_part, fragment = dest.split("#", 2)
    path_part = "" if path_part.nil?
    query = path_part.index("?")
    path_part = path_part[0...query] if query
    begin
      path_part = percent_decode(path_part)
      fragment = percent_decode(fragment) unless fragment.nil?
    rescue ArgumentError
      errors << [relative, line, "invalid link encoding", shown]
      return
    end

    candidate = if path_part.empty?
      File.expand_path(source)
    else
      base = path_part.start_with?("/") ? root : File.dirname(source)
      relative_dest = path_part.start_with?("/") ? path_part.delete_prefix("/") : path_part
      File.expand_path(relative_dest, base)
    end
    unless inside?(candidate, root)
      errors << [relative, line, "link escapes repository", shown]
      return
    end

    if File.symlink?(candidate)
      begin
        real = File.realpath(candidate)
      rescue SystemCallError
        errors << [relative, line, "missing file", shown]
        return
      end
      unless inside?(real, root)
        errors << [relative, line, "link escapes repository", shown]
        return
      end
    end
    unless File.exist?(candidate)
      errors << [relative, line, "missing file", shown]
      return
    end
    return if fragment.nil? || fragment.empty?
    if File.directory?(candidate) || !markdown?(candidate)
      return if File.file?(candidate) && fragment.match?(LINE_ANCHOR)

      errors << [relative, line, "missing heading anchor", shown]
      return
    end

    ids = heading_cache[candidate] ||= begin
      target = texts[candidate] ||= read_utf8(candidate)
      target.nil? ? [] : heading_ids(target)
    end
    return if ids.include?(fragment)

    errors << [relative, line, "missing heading anchor", shown]
  end

  def self.format(file, line, reason, target)
    "#{file}:#{line}: #{reason}: #{target}"
  end

  def self.read_utf8(path)
    text = File.binread(path)
    text.force_encoding(Encoding::UTF_8)
    text.valid_encoding? ? text : nil
  rescue SystemCallError
    nil
  end

  def self.inside?(path, root)
    base = File.expand_path(root)
    path == base || path.start_with?(base + "/")
  end

  def self.markdown?(path)
    path.downcase.end_with?(".md", ".markdown")
  end

  def self.percent_decode(text)
    raise ArgumentError, "bad percent escape" if text.match?(/%(?![0-9A-Fa-f]{2})/)

    decoded = text.gsub(/%([0-9A-Fa-f]{2})/) { [Regexp.last_match(1)].pack("H*") }
    decoded.force_encoding(Encoding::UTF_8)
    raise ArgumentError, "bad utf-8" unless decoded.valid_encoding?

    decoded
  end

  def self.fence_open(line, container = 0)
    match = /\A( {#{container},#{container + 3}})(`{3,}|~{3,})(.*)\z/.match(line)
    return nil unless match
    return nil if match[2].start_with?("`") && match[3].include?("`")

    [match[2][0], match[2].length, container]
  end

  def self.fence_close?(line, char, len, container = 0)
    line.match?(/\A {#{container},#{container + 3}}#{Regexp.escape(char)}{#{len},}[ \t]*\z/)
  end

  def self.strip_blockquote(line)
    stripped = line.dup
    stripped = stripped.sub(/\A {0,3}> ?/, "") while stripped.match?(/\A {0,3}>/)
    stripped
  end

  def self.strip_html_comment(line, in_comment)
    visible = +""
    index = 0
    while index < line.length
      if in_comment
        close = line.index("-->", index)
        return [visible, true] unless close

        in_comment = false
        index = close + 3
        next
      end

      if line[index] == "`"
        length = 1
        length += 1 while index + length < line.length && line[index + length] == "`"
        closer = line.index("`" * length, index + length)
        if closer
          visible << line[index, closer + length - index]
          index = closer + length
          next
        end
      end

      if line[index, 4] == "<!--"
        in_comment = true
        index += 4
        next
      end

      visible << line[index]
      index += 1
    end
    [visible, in_comment]
  end

  def self.leading_indent(line)
    indent = 0
    line.each_char do |char|
      case char
      when " " then indent += 1
      when "\t" then indent += 4
      else break
      end
    end
    indent
  end

  def self.list_item_content_indent(line)
    match = LIST_MARKER.match(line)
    return nil unless match

    match[1].length + match[2].length + 1
  end

  def self.mask_inline_code(text)
    extract_code_spans(text, keep: false)
  end

  def self.extract_code_spans(text, keep: true)
    spans = []
    out = +""
    index = 0
    while index < text.length
      if text[index] == "`"
        length = 1
        length += 1 while index + length < text.length && text[index + length] == "`"
        closer = text.index("`" * length, index + length)
        if closer
          content = text[(index + length)...closer]
          if keep
            spans << content
            out << "\u0000#{spans.length - 1}\u0000"
          end
          index = closer + length
          next
        end
      end
      out << text[index]
      index += 1
    end
    keep ? [out, spans] : out
  end

  def self.definition_destination(rest)
    rest = rest.strip
    if rest.start_with?("<")
      close = rest.index(">")
      return nil unless close

      rest[1...close].strip
    else
      rest.split(/[ \t]/, 2).first
    end
  end

  def self.scan_inline_destinations(line, dests)
    index = 0
    while index < line.length
      if line[index] == "]" && line[index + 1] == "(" && unescaped?(line, index)
        parsed = read_destination(line, index + 2)
        if parsed
          dest, index = parsed
          dests << dest.strip
          next
        end
      end
      index += 1
    end
  end

  def self.read_destination(line, index)
    index += 1 while line[index] == " " || line[index] == "\t"
    return nil if index.nil? || index >= line.length

    if line[index] == "<"
      close = line.index(">", index + 1)
      return nil unless close

      [line[(index + 1)...close], close + 1]
    else
      start = index
      depth = 0
      while index < line.length
        char = line[index]
        if char == "\\" && index + 1 < line.length
          index += 2
          next
        end
        if char == "("
          depth += 1
        elsif char == ")" && depth.positive?
          depth -= 1
        elsif char == ")" || ((char == " " || char == "\t") && depth.zero?)
          break
        end
        index += 1
      end
      [line[start...index], index]
    end
  end

  def self.scan_html_destinations(line, dests)
    line.scan(/<[^>]+>/).each do |tag|
      next unless tag.match?(/\A<\s*(?:a|img)\b/i)

      tag.scan(/\b(?:href|src)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>`]+))/i) do |double, single, bare|
        dests << (double || single || bare).to_s.strip
      end
    end
  end

  def self.scan_autolinks(line, dests)
    line.scan(/<((?:https?|mailto):[^>\s]+)>/i) { dests << Regexp.last_match(1) }
  end

  def self.unescaped?(text, index)
    slashes = 0
    cursor = index - 1
    while cursor >= 0 && text[cursor] == "\\"
      slashes += 1
      cursor -= 1
    end
    slashes.even?
  end

  def self.decode_entities(text)
    text = text.gsub(/&#(\d+);/) { codepoint(Regexp.last_match(1).to_i) }
    text = text.gsub(/&#x([0-9A-Fa-f]+);/i) { codepoint(Regexp.last_match(1).to_i(16)) }
    text.gsub("&lt;", "<").gsub("&gt;", ">").gsub("&quot;", '"')
        .gsub("&#39;", "'").gsub("&apos;", "'").gsub("&amp;", "&")
  end

  def self.codepoint(code)
    return "&##{code};" unless code.positive? && code <= 0x10FFFF

    [code].pack("U")
  rescue RangeError
    "&##{code};"
  end

  def self.strip_emphasis(text)
    previous = nil
    while previous != text
      previous = text
      text = text.gsub(/\*\*([^*]+)\*\*/, '\1')
      text = text.gsub(/__([^_]+)__/, '\1')
      text = text.gsub(/(?<![\p{L}\p{N}_])\*([^*\n]+)\*(?![\p{L}\p{N}_])/, '\1')
      text = text.gsub(/(?<![\p{L}\p{N}_])_([^_\n]+)_(?![\p{L}\p{N}_])/, '\1')
    end
    text
  end
  private_class_method :check_destination, :format, :read_utf8, :inside?, :markdown?,
                       :percent_decode, :fence_open, :fence_close?, :strip_blockquote,
                       :strip_html_comment, :leading_indent,
                       :list_item_content_indent, :mask_inline_code, :extract_code_spans,
                       :definition_destination, :scan_inline_destinations, :read_destination,
                       :scan_html_destinations, :scan_autolinks, :unescaped?, :decode_entities,
                       :codepoint, :strip_emphasis, :visible_heading, :visible_text
end

exit DocsLinkChecker.run if $PROGRAM_NAME == __FILE__
