#!/usr/bin/env ruby

require "ipaddr"
require "net/http"
require "openssl"
require "resolv"
require "timeout"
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
  BODY_LIMIT = 512
  USER_AGENT = "octostate-docs-link-monitor/1.0 (+https://github.com/orang-gaboets/octostate)"
  STOP_READING = Class.new(StandardError)
  DEADLINE_EXCEEDED = Class.new(StandardError)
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
               summary_path: ENV.fetch("GITHUB_STEP_SUMMARY", nil), clock: method(:monotonic_now))
    root = argv.fetch(0, Dir.pwd)
    unless File.directory?(root)
      warn "not a directory: #{root}"
      return 2
    end

    links = collect(root)
    results = check_all(
      links,
      client: client || method(:default_fetch),
      resolver: resolver || method(:default_resolver),
      sleeper: sleeper || method(:default_sleep),
      deadline: clock.call + BUDGET_SECONDS,
      clock: clock,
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

  def self.check_all(links, client:, resolver:, sleeper:, deadline:, concurrency:, clock: method(:monotonic_now))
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
          if expired?(deadline, clock)
            results << budget_result(group)
          else
            results << check_group(group, client: client, resolver: resolver, sleeper: sleeper,
                                           gate: gate, deadline: deadline, clock: clock)
          end
        end
      end
    end
    workers.each(&:join)
    out = []
    results.size.times { out << results.pop }
    out.sort_by { |result| [result.sources.first, result.url.to_s] }
  end

  def self.default_fetch(uri, ipaddr, remaining)
    return budget_error if remaining <= 0

    deadline = monotonic_now + remaining
    timeout = [remaining, OPEN_TIMEOUT].min
    read_timeout = [remaining, READ_TIMEOUT].min
    http_fetch(uri, ipaddr: ipaddr, open_timeout: timeout, read_timeout: read_timeout,
                    deadline: deadline, clock: method(:monotonic_now))
  end

  def self.http_fetch(uri, ipaddr: nil, open_timeout: OPEN_TIMEOUT, read_timeout: READ_TIMEOUT,
                      deadline: nil, clock: nil)
    clock ||= method(:monotonic_now)
    if deadline
      remaining = deadline - clock.call
      return budget_error if remaining <= 0

      open_timeout = [open_timeout, remaining].min
      read_timeout = [read_timeout, remaining].min
    end

    # nil disables ENV proxy lookup so a proxy cannot bypass the address check.
    http = Net::HTTP.new(uri.host, uri.port, nil)
    http.ipaddr = ipaddr if ipaddr
    http.open_timeout = open_timeout
    http.read_timeout = read_timeout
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
    watchdog = start_deadline_watchdog(http, deadline, clock)
    begin
      begin
        begin
          run_http_request(http, request, deadline, clock) do |response|
            status = response.code.to_i
            location = response["location"]
            location = location.first if location.is_a?(Array)
            read = 0
            response.read_body do |chunk|
              raise STOP_READING if deadline && clock.call >= deadline

              read += chunk.bytesize
              raise STOP_READING if read >= BODY_LIMIT
            end
          end
        rescue STOP_READING
          # Status and Location are already captured. Raising skips Net::HTTP's
          # post-block body drain, and the transport closes the connection.
        end
        return budget_error if deadline && clock.call >= deadline

        { status: status, location: location, error: nil }
      rescue DEADLINE_EXCEEDED
        budget_error
      rescue Net::OpenTimeout, Net::ReadTimeout
        deadline && clock.call >= deadline ? budget_error : { status: nil, location: nil, error: "timeout" }
      rescue OpenSSL::SSL::SSLError
        deadline && clock.call >= deadline ? budget_error : { status: nil, location: nil, error: "tls error" }
      rescue SystemCallError, SocketError, IOError
        deadline && clock.call >= deadline ? budget_error : { status: nil, location: nil, error: "connection error" }
      ensure
        # Timeout delivers DEADLINE_EXCEEDED on the next blocking call. The
        # request rescue has already finished by the time the watchdog is joined.
        begin
          stop_deadline_watchdog(watchdog)
        ensure
          close_http(http)
        end
      end
    rescue DEADLINE_EXCEEDED
      budget_error
    end
  end

  def self.run_http_request(http, request, deadline, clock)
    operation = lambda do
      http.start do
        # Connection setup can finish after the deadline while started? was
        # still false. Do not send the request in that case.
        raise DEADLINE_EXCEEDED if deadline && clock.call >= deadline

        http.request(request) { |response| yield response }
      end
    end
    return operation.call unless deadline

    remaining = deadline - clock.call
    raise DEADLINE_EXCEEDED if remaining <= 0

    Timeout.timeout(remaining, DEADLINE_EXCEEDED) { operation.call }
  end

  def self.budget_error
    { status: nil, location: nil, error: "budget exhausted" }
  end

  def self.start_deadline_watchdog(http, deadline, clock)
    return nil unless deadline

    thread = Thread.new do
      loop do
        remaining = deadline - clock.call
        break if remaining <= 0

        sleep [remaining, 0.02].min
      end
      interrupt_http(http)
    rescue IOError, SystemCallError
      nil
    end
    thread.report_on_exception = false
    thread
  end

  def self.stop_deadline_watchdog(watchdog)
    return unless watchdog

    watchdog.kill
    watchdog.join
  rescue IOError, SystemCallError
    nil
  end

  def self.close_http(http)
    interrupt_http(http)
  end

  def self.interrupt_http(http)
    begin
      http.finish if http.started?
    rescue IOError, SystemCallError
      nil
    end
    socket = http.instance_variable_get(:@socket)
    socket.close if socket && socket.respond_to?(:closed?) && !socket.closed?
  rescue IOError, SystemCallError
    nil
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
    shown = "#{origin_of(uri)}#{uri.path}"
    shown += "?<redacted>" if uri.query
    shown += "#<redacted>" if uri.fragment
    shown
  rescue URI::InvalidURIError, URI::InvalidComponentError
    "<unparsed>"
  end

  def self.redact_origin(url)
    return "<unparsed>" if url.nil?

    origin_of(URI.parse(url))
  rescue URI::InvalidURIError, URI::InvalidComponentError
    "<unparsed>"
  end

  def self.origin_of(uri)
    origin = "#{uri.scheme}://#{uri.host}"
    default_port = uri.scheme == "https" ? 443 : 80
    origin += ":#{uri.port}" if uri.port && uri.port != default_port
    origin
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

  def self.check_group(group, client:, resolver:, sleeper:, gate:, deadline:, clock:)
    sources = group[:sources]
    if group[:invalid]
      return Result.new(sources: sources, classification: :excluded, url: nil,
                         detail: "unparsed URL", final_url: nil)
    end
    return budget_result(group) if expired?(deadline, clock)

    safety, detail, = target_safety(group[:key], resolver, deadline: deadline, clock: clock)
    return Result.new(sources: sources, classification: safety_class(safety), url: group[:url],
                       detail: detail, final_url: nil) unless safety == :ok

    classification, detail, final = fetch_following(
      group[:key], client: client, resolver: resolver, sleeper: sleeper, gate: gate,
                   deadline: deadline, clock: clock
    )
    Result.new(sources: sources, classification: classification, url: group[:url],
               detail: detail, final_url: final)
  rescue StandardError => error
    warn "link check error: #{error.class}"
    Result.new(sources: sources, classification: :inconclusive, url: group[:url],
               detail: "checker error", final_url: nil)
  end

  def self.budget_result(group)
    Result.new(sources: group[:sources], classification: :inconclusive, url: group[:url],
               detail: "budget exhausted", final_url: nil)
  end

  def self.safety_class(safety)
    safety == :inconclusive ? :inconclusive : :excluded
  end

  def self.fetch_following(url, client:, resolver:, sleeper:, gate:, deadline:, clock:)
    current = url
    seen = { current => true }
    redirected = false
    (MAX_REDIRECTS + 1).times do |hop|
      return [:inconclusive, "budget exhausted", nil] if expired?(deadline, clock)

      safety, detail, ipaddr = target_safety(current, resolver, deadline: deadline, clock: clock)
      return [safety_class(safety), detail, nil] unless safety == :ok

      host = URI(current).host.to_s.downcase
      if (reason = gate.blocked?(host))
        return [:inconclusive, reason, nil]
      end

      outcome = with_retries(current, client, resolver, sleeper, deadline, clock, ipaddr, gate, host)
      if outcome[:error] == "budget exhausted"
        return [:inconclusive, "budget exhausted", nil]
      end
      if ["host rate limited", "host unavailable"].include?(outcome[:error])
        return [:inconclusive, outcome[:error], nil]
      end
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
      if PERSISTENT_STATUSES.include?(status)
        return confirm_persistent(current, status, final, redirected, client, resolver, sleeper,
                                  deadline, clock, gate)
      end

      return [:inconclusive, status.to_s, final]
    end
    [:inconclusive, "too many redirects", nil]
  end

  def self.confirm_persistent(url, status, final, redirected, client, resolver, sleeper, deadline, clock, gate)
    return [:inconclusive, "budget exhausted", final] if expired?(deadline, clock)

    host = URI(url).host.to_s.downcase
    if (reason = gate.blocked?(host))
      return [:inconclusive, reason, final]
    end

    wait = [backoff(0), deadline - clock.call].min
    return [:inconclusive, "budget exhausted", final] if wait <= 0

    sleeper.call(wait)
    return [:inconclusive, "budget exhausted", final] if expired?(deadline, clock)
    if (reason = gate.blocked?(host))
      return [:inconclusive, reason, final]
    end

    safety, detail, ipaddr = target_safety(url, resolver, deadline: deadline, clock: clock)
    return [safety_class(safety), detail, final] unless safety == :ok

    remaining = deadline - clock.call
    outcome = client.call(URI(url), ipaddr, remaining) || { status: nil, location: nil, error: "connection error" }
    return [:inconclusive, "budget exhausted", final] if outcome[:error] == "budget exhausted"
    if outcome[:error]
      gate.note_soft_failure(host)
      return [:inconclusive, outcome[:error], final]
    end
    if outcome[:status] == 429
      gate.block(host, "host rate limited")
      return [:inconclusive, "429", final]
    end
    return [:persistent, status.to_s, final] if PERSISTENT_STATUSES.include?(outcome[:status])
    return [:inconclusive, outcome[:status].to_s, final] unless (200..299).cover?(outcome[:status])

    [redirected ? :redirect : :ok, outcome[:status].to_s, final]
  end

  def self.with_retries(url, client, resolver, sleeper, deadline, clock, ipaddr, gate, host)
    last = nil
    MAX_ATTEMPTS.times do |attempt|
      return({ status: nil, location: nil, error: "budget exhausted" }) if expired?(deadline, clock)
      if (reason = gate.blocked?(host))
        return({ status: nil, location: nil, error: reason })
      end

      if attempt.positive?
        safety, detail, ipaddr = target_safety(url, resolver, deadline: deadline, clock: clock)
        unless safety == :ok
          return({ status: nil, location: nil, error: detail })
        end
      end

      remaining = deadline - clock.call
      last = client.call(URI(url), ipaddr, remaining) || { status: nil, location: nil, error: "connection error" }
      break if last[:status] == 429
      break if last[:error].nil? && last[:status] && !RETRY_STATUSES.include?(last[:status])
      break if attempt == MAX_ATTEMPTS - 1

      wait = [backoff(attempt), deadline - clock.call].min
      return({ status: nil, location: nil, error: "budget exhausted" }) if wait <= 0

      sleeper.call(wait)
    end
    last
  end

  def self.backoff(attempt)
    [0.5 * (attempt + 1), 2].min
  end

  def self.target_safety(url, resolver, deadline:, clock:)
    return [:inconclusive, "budget exhausted", nil] if expired?(deadline, clock)

    uri = URI.parse(url)
    scheme = uri.scheme.to_s.downcase
    return [:exclude, "unsupported scheme", nil] unless scheme == "http" || scheme == "https"
    return [:exclude, "credential in URL", nil] if uri.user || uri.password
    return [:exclude, "missing host", nil] if uri.host.nil? || uri.host.empty?

    expected = scheme == "https" ? 443 : 80
    return [:exclude, "unsupported port", nil] unless uri.port == expected

    host = uri.host.downcase.delete_suffix(".")
    return [:exclude, "special-use host", nil] if special_use_host?(host)
    return [:exclude, "numeric host", nil] if host.match?(/\A\d+\z/) || host.match?(/\A0x[0-9a-f]+\z/i)

    literal = ip_literal?(host)
    if literal
      return [:exclude, "non-public address", nil] unless public_ip?(host)

      return [:ok, nil, host]
    end

    remaining = deadline - clock.call
    return [:inconclusive, "budget exhausted", nil] if remaining <= 0

    addresses = begin
      Timeout.timeout(remaining) { resolver.call(host) }
    rescue Timeout::Error
      return [:inconclusive, "budget exhausted", nil]
    end
    return [:inconclusive, "unresolved host", nil] if addresses.nil? || addresses.empty?
    return [:exclude, "non-public address", nil] if addresses.any? { |address| !public_ip?(address) }

    [:ok, nil, addresses.first]
  rescue URI::InvalidURIError, URI::InvalidComponentError
    [:exclude, "unparsed URL", nil]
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
      shown = "#{shown} -> #{redact_origin(result.final_url)}"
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

  def self.monotonic_now
    Process.clock_gettime(Process::CLOCK_MONOTONIC)
  end

  def self.expired?(deadline, clock)
    clock.call >= deadline
  end
  private_class_method :check_group, :budget_result, :safety_class, :fetch_following,
                       :confirm_persistent, :with_retries, :backoff, :target_safety,
                       :special_use_host?, :ip_literal?, :group_links, :request_url,
                       :append_section, :row, :default_resolver, :default_sleep,
                       :monotonic_now, :expired?, :budget_error, :run_http_request,
                       :start_deadline_watchdog, :stop_deadline_watchdog, :close_http,
                       :interrupt_http, :origin_of
end

exit DocsExternalLinks.run if $PROGRAM_NAME == __FILE__
