# The Ruby program of TestCodeStacks; see save.c.
class Store
  def save_order(path)
    File.open(path, "w") do |out| # the open
      out.write("order")
    end
  end
end

def handle(store, path)
  store.save_order(path) # the call
end

puts Process.pid
$stdout.flush
sleep 0.01 until File.exist?(ENV["IORMESH_WORKLOAD_STARTUP_FILE"])
20.times do
  handle(Store.new, ARGV.last)
  sleep 0.01
end
