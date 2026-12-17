#!/usr/bin/env ruby

require "ipaddr"
require "net/http"
require "openssl"
require "resolv"
require "uri"

require_relative "check-doc-links"

# Weekly public HTTP(S) monitor. Inconclusive responses do not fail the run.
module DocsExternalLinks
  Link = Struct.new(:file, :line, :url, keyword_init: true)
  Result = Struct.new(:sources, :classification, :url, :detail, :final_url, keyword_init: true)

  MAX_CONCURRENCY = 4
  MAX_ATTEMPTS = 3
  MAX_REDIRECTS = 5
  OPEN_TIMEOUT = 10
  READ_TIMEOUT = 10
  BUDGET_SECONDS = 8 * 60
  USER_AGENT = "octostate-docs-link-monitor/1.0 (+https://github.com/orang-gaboets/octostate)"
  REDIRECT_STATUSES = [301, 302, 303, 307, 308].freeze
  RETRY_STATUSES = [408, 500, 502, 503, 504].freeze
  PERSISTENT_STATUSES = [404, 410].freeze
  CGNAT = IPAddr.new("100.64.0.0/10")
  THIS_NET = IPAddr.new("0.0.0.0/8")
  MULTICAST_V4 = IPAddr.new("224.0.0.0/4")
  RESERVED_V4 = IPAddr.new("240.0.0.0/4")
  MULTICAST_V6 = IPAddr.new("ff00::/8")
  SITE_LOCAL_V6 = IPAddr.new("fec0::/10")
  DOC_NETS = [
    IPAddr.new("192.0.2.0/24"),
    IPAddr.new("198.51.100.0/24"),
    IPAddr.new("203.0.113.0/24"),
    IPAddr.new("198.18.0.0/15"),
    IPAddr.new("2001:db8::/32")
  ].freeze

  def self.run(argv = ARGV, client: nil, resolver: nil, sleeper: nil, output: $stdout,
               summary_path: ENV.fetch("GITHUB_STEP_SUMMARY", nil), clock: -> { Time.now })
    root = argv.fetch(0, Dir.pwd)
    unless File.directory?(root)
      warn "not a directory: #{root}"
      return 2
    end

    links = collect(root)
    results = check_all(
      links,
      client: client || method(:http_fetch),
      resolver: resolver || method(:default_resolver),
      sleeper: sleeper || method(:default_sleep),
      deadline: clock.call + BUDGET_SECONDS,
      concurrency: MAX_CONCURRENCY
    )
    report = render(results, references: links.length)
    output.write(report)
    if summary_path && !summary_path.empty?
      File.open(summary_path, "a") { |file| file.write(report) }
    end
    results.any? { |result| result.classification == :persistent } ? 1 : 0
  end

  def self.collect(root)
    root = File.expand_path(root)
    links = []
    DocsLinkChecker.each_destination(root) do |path, line, dest|
      next unless dest.match?(/\Ahttps?:\/\//i)

      links << Link.new(file: DocsLinkChecker.relative_path(path, root), line: line, url: dest.strip)
    end
    links
  end

  def self.check_all(links, client:, resolver:, sleeper:, deadline:, concurrency:)
    groups = group_links(links)
    return [] if groups.empty?

    queue = Queue.new
    groups.each { |group| queue << group }
    results = Queue.new
    gate = HostGate.new
    workers = Array.new([concurrency, groups.length].min) do
      Thread.new do
        loop do
          group = begin
            queue.pop(true)
          rescue ThreadError
            break
          end
          results << check_group(group, client: client, resolver: resolver, sleeper: sleeper,
                                         gate: gate, deadline: deadline)
        end
      end
    end
    workers.each(&:join)
    out = []
    results.size.times { out << results.pop }
    out.sort_by { |result| [result.sources.first, result.url.to_s] }
  end

  def self.http_fetch(uri)
    http = Net::HTTP.new(uri.host, uri.port)
    http.open_timeout = OPEN_TIMEOUT
    http.read_timeout = READ_TIMEOUT
    http.max_retries = 0 if http.respond_to?(:max_retries=)
    if uri.scheme == "https"
      http.use_ssl = true
      http.verify_mode = OpenSSL::SSL::VERIFY_PEER
    end
    request = Net::HTTP::Get.new(uri)
    request["User-Agent"] = USER_AGENT
    request["Accept"] = "*/*"
    status = nil
    location = nil
    http.start do
      http.request(request) do |response|
        status = response.code.to_i
        location = response["location"]
        location = location.first if location.is_a?(Array)
        read = 0
        response.read_body do |chunk|
          read += chunk.bytesize
          break if read >= 512
        end
      end
    end
    { status: status, location: location, error: nil }
  rescue Net::OpenTimeout, Net::ReadTimeout
    { status: nil, location: nil, error: "timeout" }
  rescue OpenSSL::SSL::SSLError
    { status: nil, location: nil, error: "tls error" }
  rescue SystemCallError, SocketError, IOError
    { status: nil, location: nil, error: "connection error" }
  end

  def self.public_ip?(ip)
    addr = IPAddr.new(ip)
    addr = addr.native if addr.ipv4_mapped?
    return false if addr.loopback? || addr.private? || addr.link_local?
    return false if addr.ipv4? && (THIS_NET.include?(addr) || CGNAT.include?(addr) ||
      MULTICAST_V4.include?(addr) || RESERVED_V4.include?(addr))
    return false if addr.ipv6? && (addr == IPAddr.new("::") || MULTICAST_V6.include?(addr) ||
      SITE_LOCAL_V6.include?(addr))
    return false if DOC_NETS.any? { |net| net.include?(addr) }

    true
  rescue IPAddr::Error
    false
  end

  def self.redact(url)
    return "<unparsed>" if url.nil?

    uri = URI.parse(url)
    uri.user = nil
    uri.password = nil
    uri.to_s
  rescue URI::InvalidURIError, URI::InvalidComponentError
    "<unparsed>"
  end

  def self.render(results, references:)
    counts = Hash.new(0)
    results.each { |result| counts[result.classification] += 1 }
    lines = [
      "# External documentation links",
      "",
      "Checked #{results.length} unique URLs (#{references} references).",
      "OK #{counts[:ok]}. Redirects #{counts[:redirect]}. Persistent #{counts[:persistent]}. " \
        "Inconclusive #{counts[:inconclusive]}. Excluded #{counts[:excluded]}.",
      ""
    ]
    append_section(lines, "Persistent failures", results, :persistent)
    append_section(lines, "Redirects", results, :redirect)
    append_section(lines, "Inconclusive", results, :inconclusive)
    append_section(lines, "Excluded", results, :excluded)
    "#{lines.join("\n").rstrip}\n"
  end

  class HostGate
    def initialize
      @mutex = Mutex.new
      @blocked = {}
      @soft_failures = Hash.new(0)
    end

    def blocked?(host)
      @mutex.synchronize { @blocked[host] }
    end

    def block(host, reason)
      @mutex.synchronize { @blocked[host] ||= reason }
    end

    def note_soft_failure(host)
      @mutex.synchronize do
        @soft_failures[host] += 1
        @blocked[host] ||= "host unavailable" if @soft_failures[host] >= 2
      end
    end
  end

  def self.check_group(group, client:, resolver:, sleeper:, gate:, deadline:)
    sources = group[:sources]
    if group[:invalid]
      return Result.new(sources: sources, classification: :excluded, url: nil,
                         detail: "unparsed URL", final_url: nil)
    end

    safety, detail = target_safety(group[:key], resolver)
    return Result.new(sources: sources, classification: safety_class(safety), url: group[:url],
                       detail: detail, final_url: nil) unless safety == :ok

    classification, detail, final = fetch_following(
      group[:key], client: client, resolver: resolver, sleeper: sleeper, gate: gate, deadline: deadline
    )
    Result.new(sources: sources, classification: classification, url: group[:url],
               detail: detail, final_url: final)
  rescue StandardError => error
    warn "link check error: #{error.class}"
    Result.new(sources: sources, classification: :inconclusive, url: group[:url],
               detail: "checker error", final_url: nil)
  end

  def self.safety_class(safety)
    safety == :inconclusive ? :inconclusive : :excluded
  end

  def self.fetch_following(url, client:, resolver:, sleeper:, gate:, deadline:)
    current = url
    seen = { current => true }
    redirected = false
    (MAX_REDIRECTS + 1).times do |hop|
      safety, detail = target_safety(current, resolver)
      return [safety_class(safety), detail, nil] unless safety == :ok
      return [:inconclusive, "budget exhausted", nil] if Time.now >= deadline

      host = URI(current).host.to_s.downcase
      if (reason = gate.blocked?(host))
        return [:inconclusive, reason, nil]
      end

      outcome = with_retries(current, client, sleeper)
      if outcome[:error]
        gate.note_soft_failure(host)
        return [:inconclusive, outcome[:error], nil]
      end

      status = outcome[:status]
      if status == 429
        gate.block(host, "host rate limited")
        return [:inconclusive, "429", nil]
      end
      if REDIRECT_STATUSES.include?(status)
        return [:inconclusive, "too many redirects", nil] if hop == MAX_REDIRECTS

        location = outcome[:location].to_s
        return [:inconclusive, "redirect without location", nil] if location.empty?

        begin
          nxt = URI.join(current, location).to_s
        rescue URI::InvalidURIError, URI::InvalidComponentError
          return [:inconclusive, "invalid redirect", nil]
        end
        return [:inconclusive, "too many redirects", nil] if seen[nxt]

        seen[nxt] = true
        redirected = true
        current = nxt
        next
      end

      final = redirected ? current : nil
      if (200..299).cover?(status)
        return [redirected ? :redirect : :ok, status.to_s, final]
      end
      return [:persistent, status.to_s, final] if PERSISTENT_STATUSES.include?(status)

      return [:inconclusive, status.to_s, final]
    end
    [:inconclusive, "too many redirects", nil]
  end

  def self.with_retries(url, client, sleeper)
    last = nil
    MAX_ATTEMPTS.times do |attempt|
      last = client.call(URI(url)) || { status: nil, location: nil, error: "connection error" }
      break if last[:status] == 429
      break if last[:error].nil? && last[:status] && !RETRY_STATUSES.include?(last[:status])
      break if attempt == MAX_ATTEMPTS - 1

      sleeper.call(backoff(attempt))
    end
    last
  end

  def self.backoff(attempt)
    [0.5 * (attempt + 1), 2].min
  end

  def self.target_safety(url, resolver)
    uri = URI.parse(url)
    scheme = uri.scheme.to_s.downcase
    return [:exclude, "unsupported scheme"] unless scheme == "http" || scheme == "https"
    return [:exclude, "credential in URL"] if uri.user || uri.password
    return [:exclude, "missing host"] if uri.host.nil? || uri.host.empty?

    expected = scheme == "https" ? 443 : 80
    return [:exclude, "unsupported port"] unless uri.port == expected

    host = uri.host.downcase.delete_suffix(".")
    return [:exclude, "special-use host"] if special_use_host?(host)
    return [:exclude, "numeric host"] if host.match?(/\A\d+\z/) || host.match?(/\A0x[0-9a-f]+\z/i)

    literal = ip_literal?(host)
    if literal
      return [:exclude, "non-public address"] unless public_ip?(host)

      return [:ok, nil]
    end

    addresses = resolver.call(host)
    return [:inconclusive, "unresolved host"] if addresses.nil? || addresses.empty?
    return [:exclude, "non-public address"] if addresses.any? { |address| !public_ip?(address) }

    [:ok, nil]
  rescue URI::InvalidURIError, URI::InvalidComponentError
    [:exclude, "unparsed URL"]
  end

  def self.special_use_host?(host)
    host == "localhost" || host == "localhost.localdomain" ||
      host.end_with?(".localhost", ".local", ".internal", ".localdomain")
  end

  def self.ip_literal?(host)
    IPAddr.new(host)
    true
  rescue IPAddr::Error
    false
  end

  def self.group_links(links)
    groups = {}
    order = []
    links.sort_by { |link| [link.file, link.line, link.url] }.each do |link|
      key = request_url(link.url)
      map_key = key || "invalid:#{link.file}:#{link.line}:#{order.length}"
      unless groups[map_key]
        groups[map_key] = { key: key, url: key ? link.url : nil, sources: [], invalid: key.nil? }
        order << map_key
      end
      groups[map_key][:sources] << [link.file, link.line]
    end
    order.map { |key| groups[key] }
  end

  def self.request_url(url)
    uri = URI.parse(url)
    uri.fragment = nil
    uri.to_s
  rescue URI::InvalidURIError, URI::InvalidComponentError
    nil
  end

  def self.append_section(lines, title, results, classification)
    chosen = results.select { |result| result.classification == classification }
    return if chosen.empty?

    lines << "## #{title}"
    lines << ""
    chosen.each { |result| lines << row(result) }
    lines << ""
  end

  def self.row(result)
    sources = result.sources.map { |file, line| "#{file}:#{line}" }.join(", ")
    shown = redact(result.url)
    if result.final_url && result.final_url != request_url(result.url)
      shown = "#{shown} -> #{redact(result.final_url)}"
    end
    "- #{sources} #{shown} (#{result.detail})"
  end

  def self.default_resolver(host)
    Resolv.getaddresses(host)
  rescue Resolv::ResolvError
    []
  end

  def self.default_sleep(seconds)
    sleep seconds
  end
  private_class_method :check_group, :safety_class, :fetch_following, :with_retries, :backoff,
                       :target_safety, :special_use_host?, :ip_literal?, :group_links, :request_url,
                       :append_section, :row, :default_resolver, :default_sleep
end

exit DocsExternalLinks.run if $PROGRAM_NAME == __FILE__
