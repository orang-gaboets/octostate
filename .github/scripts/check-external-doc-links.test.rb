require "minitest/autorun"
require "open3"
require "rbconfig"
require "socket"
require "stringio"
require "tmpdir"
require "uri"

require_relative "check-external-doc-links"

CHECKER = File.join(__dir__, "check-external-doc-links.rb")

class CheckExternalDocLinksTest < Minitest::Test
  def test_public_ip_classification
    assert DocsExternalLinks.public_ip?("8.8.8.8")
    assert DocsExternalLinks.public_ip?("1.1.1.1")
    assert DocsExternalLinks.public_ip?("2001:4860:4860::8888")
    refute DocsExternalLinks.public_ip?("127.0.0.1")
    refute DocsExternalLinks.public_ip?("::1")
    refute DocsExternalLinks.public_ip?("10.1.2.3")
    refute DocsExternalLinks.public_ip?("172.16.0.1")
    refute DocsExternalLinks.public_ip?("192.168.1.1")
    refute DocsExternalLinks.public_ip?("169.254.169.254")
    refute DocsExternalLinks.public_ip?("100.64.0.1")
    refute DocsExternalLinks.public_ip?("0.0.0.0")
    refute DocsExternalLinks.public_ip?("255.255.255.255")
    refute DocsExternalLinks.public_ip?("224.0.0.1")
    refute DocsExternalLinks.public_ip?("240.0.0.1")
    refute DocsExternalLinks.public_ip?("192.0.2.1")
    refute DocsExternalLinks.public_ip?("198.51.100.1")
    refute DocsExternalLinks.public_ip?("203.0.113.5")
    refute DocsExternalLinks.public_ip?("198.18.0.1")
    refute DocsExternalLinks.public_ip?("fc00::1")
    refute DocsExternalLinks.public_ip?("fe80::1")
    refute DocsExternalLinks.public_ip?("::ffff:127.0.0.1")
    refute DocsExternalLinks.public_ip?("2001:db8::1")
    refute DocsExternalLinks.public_ip?("::")
  end

  def test_success_redirect_and_persistent_missing_links
    client, calls = scripted(
      "https://ok.example/a" => [{ status: 200 }],
      "https://move.example/old" => [{ status: 301, location: "https://move.example/new" }],
      "https://move.example/new" => [{ status: 200 }],
      "https://missing.example/gone" => [{ status: 404 }, { status: 404 }],
      "https://missing.example/removed" => [{ status: 410 }, { status: 410 }],
      "https://missing.example/after" => [{ status: 302, location: "https://missing.example/final" }],
      "https://missing.example/final" => [{ status: 404 }, { status: 404 }]
    )
    sleeps = []
    results = check(
      [
        link("https://ok.example/a", line: 1),
        link("https://move.example/old", line: 2),
        link("https://missing.example/gone", line: 3),
        link("https://missing.example/removed", line: 4),
        link("https://missing.example/after", line: 5)
      ],
      client: client,
      sleeper: ->(seconds) { sleeps << seconds }
    )

    assert_equal 3, sleeps.length
    assert_equal [:ok, :persistent, :persistent, :persistent, :redirect], results.map(&:classification).sort
    redirect = results.find { |result| result.classification == :redirect }
    assert_equal "https://move.example/new", redirect.final_url
    assert_includes calls, "https://move.example/new"
    assert_includes calls, "https://missing.example/final"
  end

  def test_rate_limits_auth_and_retries_stay_inconclusive
    client, calls = scripted(
      "https://limited.example/a" => [{ status: 429 }],
      "https://limited.example/b" => [{ status: 200 }],
      "https://auth.example/a" => [{ status: 401 }],
      "https://auth.example/b" => [{ status: 403 }],
      "https://flake.example/a" => [{ error: "timeout" }, { error: "timeout" }, { status: 200 }],
      "https://down.example/a" => [{ status: 500 }, { status: 500 }, { status: 500 }]
    )
    sleeps = []
    results = check(
      [
        link("https://limited.example/a", line: 1),
        link("https://limited.example/b", line: 2),
        link("https://auth.example/a", line: 3),
        link("https://auth.example/b", line: 4),
        link("https://flake.example/a", line: 5),
        link("https://down.example/a", line: 6)
      ],
      client: client,
      sleeper: ->(seconds) { sleeps << seconds }
    )

    assert_equal({
      "https://limited.example/a" => :inconclusive,
      "https://limited.example/b" => :inconclusive,
      "https://auth.example/a" => :inconclusive,
      "https://auth.example/b" => :inconclusive,
      "https://flake.example/a" => :ok,
      "https://down.example/a" => :inconclusive
    }, results.to_h { |result| [DocsExternalLinks.redact(result.url), result.classification] })
    assert_equal "401", results.find { |result| result.url == "https://auth.example/a" }.detail
    assert_equal "403", results.find { |result| result.url == "https://auth.example/b" }.detail
    assert_equal "500", results.find { |result| result.url == "https://down.example/a" }.detail
    assert_equal 1, calls.count { |url| url.start_with?("https://limited.example/") }
    assert_equal ["https://auth.example/a", "https://auth.example/b"], calls.select { |url| url.include?("auth.example") }
    assert_equal 3, calls.count { |url| url.include?("flake.example") }
    assert_equal 3, calls.count { |url| url.include?("down.example") }
    assert_equal 4, sleeps.length
    limited = results.find { |result| result.url == "https://limited.example/b" }
    assert_equal "host rate limited", limited.detail
  end

  def test_unsafe_targets_are_not_requested
    calls = []
    resolved = []
    client = lambda do |uri, *|
      calls << uri.to_s
      { status: 200 }
    end
    resolver = lambda do |host|
      resolved << host
      host == "private.test" ? ["10.1.2.3"] : ["1.1.1.1"]
    end
    urls = [
      "http://127.0.0.1/latest",
      "http://169.254.169.254/latest",
      "http://10.1.2.3/",
      "http://[::1]/",
      "https://user:secret-token@ok.example/a",
      "http://localhost/a",
      "http://metadata.google.internal/",
      "https://ok.example:8443/a",
      "https://private.test/a",
      "file:///etc/passwd",
      "javascript:alert(1)",
      "http://2130706433/",
      "https://ok.example/go"
    ]
    results = check(urls.each_with_index.map { |url, index| link(url, line: index + 1) },
                    client: client, resolver: resolver)

    assert_equal ["https://ok.example/go"], calls
    assert_equal ["private.test", "ok.example"], resolved.uniq
    secret = results.find { |result| result.sources.any? { |_file, line| line == 5 } }
    assert_equal :excluded, secret.classification
    assert_equal :excluded, results.find { |result| result.detail == "non-public address" && result.sources[0][1] == 9 }.classification
    report = DocsExternalLinks.render(results, references: urls.length)
    refute_includes report, "secret-token"
    assert_includes report, "Excluded"
  end

  def test_follows_five_redirects_and_stops_on_the_sixth
    within_limit = {}
    5.times do |index|
      within_limit["https://hop.example/#{index}"] = [{ status: 302, location: "https://hop.example/#{index + 1}" }]
    end
    within_limit["https://hop.example/5"] = [{ status: 200 }]
    client, calls = scripted(within_limit)
    results = check([link("https://hop.example/0")], client: client)

    assert_equal [:redirect], results.map(&:classification)
    assert_equal "https://hop.example/5", results.first.final_url
    assert_equal 6, calls.length

    too_many = {}
    6.times do |index|
      too_many["https://hop.example/#{index}"] = [{ status: 302, location: "https://hop.example/#{index + 1}" }]
    end
    client, calls = scripted(too_many)
    results = check([link("https://hop.example/0")], client: client)

    assert_equal [:inconclusive], results.map(&:classification)
    assert_equal "too many redirects", results.first.detail
    refute_includes calls, "https://hop.example/6"
  end

  def test_does_not_follow_redirects_to_unsafe_urls
    client, calls = scripted(
      "https://ok.example/start" => [{ status: 302, location: "https://user:secret-token@ok.example/next" }]
    )
    results = check([link("https://ok.example/start")], client: client)

    assert_equal ["https://ok.example/start"], calls
    assert_equal [:excluded], results.map(&:classification)
    assert_equal "credential in URL", results.first.detail
    report = DocsExternalLinks.render(results, references: 1)
    refute_includes report, "secret-token"
  end

  def test_budget_exhaustion_does_not_fetch
    calls = []
    client = lambda do |uri, *|
      calls << uri.to_s
      { status: 200 }
    end
    results = check([link("https://ok.example/a")], client: client, deadline: 0)

    assert_empty calls
    assert_equal [:inconclusive], results.map(&:classification)
    assert_equal "budget exhausted", results.first.detail
  end

  def test_same_url_is_fetched_once_and_code_blocks_are_ignored
    Dir.mktmpdir("external-doc-links-") do |dir|
      File.write(File.join(dir, "README.md"), <<~MD)
        [one](https://ok.example/a#section)
        [two](https://ok.example/a#other)

        ```md
        [hidden](https://hidden.example/secret)
        ```

        > ```markdown
        > [quoted](https://hidden.example/quoted)
        > ```

        <!--
        [commented](https://hidden.example/commented)
        -->

        <https://ok.example/defined>
        [ref]: https://ok.example/defined
      MD
      calls = []
      output = StringIO.new
      summary = File.join(dir, "summary.md")
      code = DocsExternalLinks.run(
        [dir],
        client: lambda do |uri, *|
          calls << uri.to_s
          { status: 404 }
        end,
        resolver: ->(_host) { ["1.1.1.1"] },
        sleeper: ->(_seconds) {},
        output: output,
        summary_path: summary,
        clock: -> { Time.now }
      )

      assert_equal 1, code
      assert_equal ["https://ok.example/a", "https://ok.example/defined"].sort, calls.uniq.sort
      refute_includes calls.join, "hidden.example"
      text = output.string
      assert_equal text, File.read(summary)
      assert_includes text, "Persistent failures"
      assert_includes text, "README.md:1"
      assert_includes text, "README.md:2"
      refute_includes text, "secret"
    end
  end

  def test_cli_prints_a_summary_without_network_when_no_http_links_exist
    Dir.mktmpdir("external-doc-links-") do |dir|
      File.write(File.join(dir, "README.md"), "[local](README.md)\n")
      stdout, stderr, status = Open3.capture3(RbConfig.ruby, CHECKER, dir)

      assert_predicate status, :success?, stderr
      assert_includes stdout, "Checked 0 unique URLs"
      assert_empty stderr
    end
  end

  def test_concurrency_stays_bounded
    started = 0
    mutex = Mutex.new
    client = lambda do |_uri, *|
      mutex.synchronize { started += 1 }
      sleep 0.2
      { status: 200 }
    end
    worker = Thread.new do
      check(
        4.times.map { |index| link("https://ok.example/#{index}", line: index + 1) },
        client: client,
        concurrency: 2
      )
    end
    deadline = Time.now + 2
    loop do
      break if mutex.synchronize { started } >= 2 || Time.now > deadline

      sleep 0.01
    end
    sleep 0.05
    assert_equal 2, mutex.synchronize { started }
    worker.join(2)
    refute_nil worker
    assert_predicate worker, :stop?
  end

  def test_repeated_connection_failures_stop_probing_the_host
    calls = []
    client = lambda do |uri, *|
      calls << uri.to_s
      { error: "connection error" }
    end
    results = check(
      [
        link("https://down.example/a", line: 1),
        link("https://down.example/b", line: 2),
        link("https://down.example/c", line: 3)
      ],
      client: client
    )

    assert_equal 6, calls.length
    assert_equal "host unavailable", results.find { |result| result.url.end_with?("/c") }.detail
  end

  def test_http_fetch_reads_status_from_a_local_response
    server = TCPServer.new("127.0.0.1", 0)
    port = server.addr[1]
    ready = Queue.new
    thread = Thread.new do
      ready << :up
      client = server.accept
      client.readpartial(2048)
      body = "secret-body"
      client.write("HTTP/1.1 404 Not Found\r\nContent-Length: #{body.bytesize}\r\nConnection: close\r\n\r\n#{body}")
      client.close
    end
    ready.pop
    result = DocsExternalLinks.http_fetch(URI("http://127.0.0.1:#{port}/missing"))
    thread.join(2)

    assert_equal 404, result[:status]
    assert_nil result[:error]
    refused = DocsExternalLinks.http_fetch(URI("http://127.0.0.1:1/missing"))
    assert_equal "connection error", refused[:error]
  ensure
    server&.close
  end

  def test_http_fetch_stops_a_slow_body_without_draining_it
    server = TCPServer.new("127.0.0.1", 0)
    port = server.addr[1]
    thread = Thread.new do
      client = server.accept
      client.readpartial(2048)
      client.write("HTTP/1.1 200 OK\r\nContent-Length: 8192\r\nConnection: close\r\n\r\n")
      client.write("a" * 1024)
      client.flush
      sleep 2
      client.write("b" * (8192 - 1024))
      client.close
    rescue Errno::EPIPE, Errno::ECONNRESET, IOError
      nil
    end
    started = Process.clock_gettime(Process::CLOCK_MONOTONIC)
    result = DocsExternalLinks.http_fetch(URI("http://127.0.0.1:#{port}/large"))
    elapsed = Process.clock_gettime(Process::CLOCK_MONOTONIC) - started
    thread.join(3)

    assert_equal 200, result[:status]
    assert_nil result[:error]
    assert_operator elapsed, :<, 1
  ensure
    server&.close
  end

  def test_http_fetch_connects_to_the_pinned_address_and_ignores_proxy_env
    server = TCPServer.new("127.0.0.1", 0)
    port = server.addr[1]
    host_header = nil
    thread = Thread.new do
      client = server.accept
      request = client.readpartial(2048)
      host_header = request[/^Host:\s*(\S+)/i, 1]
      client.write("HTTP/1.1 204 No Content\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
      client.close
    end
    previous = ENV["http_proxy"]
    ENV["http_proxy"] = "http://127.0.0.1:1"
    result = DocsExternalLinks.http_fetch(
      URI("http://pinned.example:#{port}/ok"),
      ipaddr: "127.0.0.1"
    )
    thread.join(2)

    assert_equal 204, result[:status]
    assert_equal "pinned.example:#{port}", host_header
  ensure
    if previous
      ENV["http_proxy"] = previous
    else
      ENV.delete("http_proxy")
    end
    server&.close
  end

  def test_connection_uses_the_validated_address_not_a_later_resolution
    seen = []
    client = lambda do |uri, ip, *|
      seen << [uri.host, ip]
      { status: 200 }
    end
    results = check([link("https://ok.example/a")], client: client, resolver: ->(_host) { ["1.1.1.1"] })

    assert_equal [:ok], results.map(&:classification)
    refute_empty seen
    assert seen.all? { |host, ip| host == "ok.example" && ip == "1.1.1.1" }

    resolutions = 0
    rebound = lambda do |_host|
      resolutions += 1
      resolutions == 1 ? ["1.1.1.1"] : ["127.0.0.1"]
    end
    rebound_calls = []
    rebound_client = lambda do |uri, ip, *|
      rebound_calls << [uri.host, ip]
      { status: 200 }
    end
    rebound_results = check([link("https://ok.example/b")], client: rebound_client, resolver: rebound)

    assert_equal [:excluded], rebound_results.map(&:classification)
    assert_empty rebound_calls
  end

  def test_deadline_stops_retries_and_queued_groups_without_more_network
    now = 0.0
    clock = -> { now }
    calls = []
    resolver_calls = []
    client = lambda do |uri, *|
      calls << uri.to_s
      { status: 500 }
    end
    resolver = lambda do |host|
      resolver_calls << host
      ["1.1.1.1"]
    end
    sleeper = lambda do |_seconds|
      now = 10.0
    end
    results = DocsExternalLinks.check_all(
      [link("https://slow.example/a", line: 1), link("https://slow.example/b", line: 2)],
      client: client,
      resolver: resolver,
      sleeper: sleeper,
      deadline: 5.0,
      clock: clock,
      concurrency: 1
    )

    assert_equal ["https://slow.example/a"], calls
    assert_equal ["slow.example"], resolver_calls.uniq
    assert_equal ["budget exhausted", "budget exhausted"], results.map(&:detail)
  end

  def test_redacts_query_and_fragment_values_in_stdout_and_summary
    Dir.mktmpdir("external-doc-links-") do |dir|
      File.write(File.join(dir, "README.md"), <<~MD)
        [secret](https://ok.example/a?token=query-secret#fragment-secret)
      MD
      output = StringIO.new
      summary = File.join(dir, "summary.md")
      client = lambda do |uri, *|
        if uri.path == "/a"
          { status: 302, location: "https://ok.example/b?sig=redirect-secret#redirect-fragment" }
        else
          { status: 200 }
        end
      end
      DocsExternalLinks.run(
        [dir],
        client: client,
        resolver: ->(_host) { ["1.1.1.1"] },
        sleeper: ->(_seconds) {},
        output: output,
        summary_path: summary,
        clock: -> { Process.clock_gettime(Process::CLOCK_MONOTONIC) }
      )
      text = output.string + File.read(summary)

      assert_includes text, "README.md:1"
      assert_includes text, "https://ok.example/a?<redacted>#<redacted>"
      assert_includes text, "-> https://ok.example"
      refute_includes text, "query-secret"
      refute_includes text, "fragment-secret"
      refute_includes text, "redirect-secret"
      refute_includes text, "redirect-fragment"
      refute_includes text, "/b"
    end
  end

  def test_redacts_opaque_queries_and_redirect_paths
    Dir.mktmpdir("external-doc-links-") do |dir|
      File.write(File.join(dir, "README.md"), "[opaque](https://ok.example/a?synthetic-secret)\n")
      output = StringIO.new
      summary = File.join(dir, "summary.md")
      client = lambda do |uri, *|
        if uri.path == "/a"
          { status: 302, location: "https://ok.example/redirect-secret-path?opaque-redirect" }
        else
          { status: 200 }
        end
      end
      DocsExternalLinks.run(
        [dir],
        client: client,
        resolver: ->(_host) { ["1.1.1.1"] },
        sleeper: ->(_seconds) {},
        output: output,
        summary_path: summary,
        clock: -> { Process.clock_gettime(Process::CLOCK_MONOTONIC) }
      )
      stdout = output.string
      summary_text = File.read(summary)

      [stdout, summary_text].each do |text|
        assert_includes text, "https://ok.example/a?<redacted>"
        assert_includes text, "-> https://ok.example"
        refute_includes text, "synthetic-secret"
        refute_includes text, "redirect-secret-path"
        refute_includes text, "opaque-redirect"
      end
    end
  end

  def test_wall_clock_deadline_stops_a_trickling_response
    server = TCPServer.new("127.0.0.1", 0)
    port = server.addr[1]
    thread = Thread.new do
      client = server.accept
      client.readpartial(2048)
      client.write("HTTP/1.1 200 OK\r\nContent-Length: 20\r\nConnection: close\r\n\r\n")
      20.times do
        client.write("x")
        client.flush
        sleep 0.15
      end
      client.close
    rescue Errno::EPIPE, Errno::ECONNRESET, IOError
      nil
    end
    calls = []
    clock = -> { Process.clock_gettime(Process::CLOCK_MONOTONIC) }
    client = lambda do |uri, _ip, remaining|
      calls << uri.path
      DocsExternalLinks.http_fetch(
        URI("http://127.0.0.1:#{port}#{uri.path}"),
        ipaddr: "127.0.0.1",
        deadline: clock.call + remaining,
        clock: clock
      )
    end
    started = clock.call
    results = DocsExternalLinks.check_all(
      [link("https://ok.example/slow", line: 1), link("https://ok.example/later", line: 2)],
      client: client,
      resolver: ->(_host) { ["1.1.1.1"] },
      sleeper: ->(_seconds) {},
      deadline: started + 0.4,
      clock: clock,
      concurrency: 1
    )
    elapsed = clock.call - started
    thread.join(4)

    assert_equal ["/slow"], calls
    assert_equal "budget exhausted", results.find { |result| result.url.end_with?("/slow") }.detail
    assert_equal "budget exhausted", results.find { |result| result.url.end_with?("/later") }.detail
    assert_operator elapsed, :<, 1.2
  ensure
    server&.close
  end

  def test_deadline_during_connection_setup_prevents_the_request
    server = TCPServer.new("127.0.0.1", 0)
    port = server.addr[1]
    requests = 0
    mutex = Mutex.new
    acceptor = Thread.new do
      loop do
        client = server.accept
        mutex.synchronize { requests += 1 }
        client.close
      end
    rescue IOError, Errno::EBADF
      nil
    end

    original_connect = Net::HTTP.instance_method(:connect)
    Net::HTTP.define_method(:connect) do
      sleep 0.6
      original_connect.bind_call(self)
    end

    calls = []
    clock = -> { Process.clock_gettime(Process::CLOCK_MONOTONIC) }
    client = lambda do |uri, _ip, remaining|
      calls << uri.path
      DocsExternalLinks.http_fetch(
        URI("http://127.0.0.1:#{port}#{uri.path}"),
        ipaddr: "127.0.0.1",
        deadline: clock.call + remaining,
        clock: clock
      )
    end
    started = clock.call
    results = DocsExternalLinks.check_all(
      [link("https://ok.example/slow", line: 1), link("https://ok.example/later", line: 2)],
      client: client,
      resolver: ->(_host) { ["1.1.1.1"] },
      sleeper: ->(_seconds) {},
      deadline: started + 0.25,
      clock: clock,
      concurrency: 1
    )
    elapsed = clock.call - started

    assert_equal ["/slow"], calls
    assert_equal 0, mutex.synchronize { requests }
    assert_equal "budget exhausted", results.find { |result| result.url.end_with?("/slow") }.detail
    assert_equal "budget exhausted", results.find { |result| result.url.end_with?("/later") }.detail
    assert_operator elapsed, :<, 0.55
  ensure
    Net::HTTP.define_method(:connect, original_connect) if original_connect
    acceptor&.kill
    server&.close
  end

  def test_confirmation_rate_limit_blocks_later_urls_on_the_same_host
    client, calls = scripted(
      "https://limited.example/a" => [{ status: 404 }, { status: 429 }],
      "https://limited.example/b" => [{ status: 200 }]
    )
    results = check(
      [link("https://limited.example/a", line: 1), link("https://limited.example/b", line: 2)],
      client: client
    )

    assert_equal ["https://limited.example/a", "https://limited.example/a"], calls
    assert_equal "429", results.find { |result| result.url.end_with?("/a") }.detail
    assert_equal "host rate limited", results.find { |result| result.url.end_with?("/b") }.detail
  end

  def test_mixed_missing_confirmation_is_not_persistent
    client, calls = scripted(
      "https://flaky.example/a" => [{ status: 404 }, { status: 200 }],
      "https://flaky.example/b" => [{ status: 404 }, { status: 403 }]
    )
    results = check(
      [link("https://flaky.example/a", line: 1), link("https://flaky.example/b", line: 2)],
      client: client
    )

    assert_equal [:ok, :inconclusive], results.map(&:classification)
    assert_equal 4, calls.length
  end

  def check(items, client:, resolver: ->(_host) { ["1.1.1.1"] }, sleeper: ->(_seconds) {},
            concurrency: 1, deadline: nil)
    clock = -> { Process.clock_gettime(Process::CLOCK_MONOTONIC) }
    deadline ||= clock.call + 30
    DocsExternalLinks.check_all(
      items, client: client, resolver: resolver, sleeper: sleeper,
             deadline: deadline, clock: clock, concurrency: concurrency
    )
  end

  def link(url, file: "README.md", line: 1)
    DocsExternalLinks::Link.new(file: file, line: line, url: url)
  end

  def scripted(map)
    calls = []
    queues = map.transform_values(&:dup)
    client = lambda do |uri, *|
      calls << uri.to_s
      response = queues.fetch(uri.to_s).shift
      raise "unexpected request for #{uri}" if response.nil?

      response
    end
    [client, calls]
  end

end
