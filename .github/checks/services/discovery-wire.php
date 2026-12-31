<?php
declare(strict_types=1);

use Hyperf\Config\Config;
use Hyperf\HttpMessage\Base\Response;
use Hyperf\HttpMessage\Stream\SwooleStream;
use Hyperf\ServiceGovernanceNacos\Client;
use Hyperf\ServiceGovernanceNacos\NacosDriver;

$home = getenv('M5_DISCOVERY_PHP');
$loader = require $home . '/root/vendor/autoload.php';
foreach (['Nacos' => 'nacos', 'ServiceGovernanceNacos' => 'service-governance-nacos', 'ServiceGovernance' => 'service-governance'] as $class => $path) {
    $loader->addPsr4('Hyperf\\' . $class . '\\', $home . '/hyperf/src/' . $path . '/src/');
}

// Exercise Hyperf's real node mapping. The pinned runtime has no Guzzle, so this
// narrow adapter fetches the list over native HTTP and returns a PSR-7 response.
final class NativeInstanceList
{
    public function list(string $name, array $filters): Response
    {
        $origin = getenv('M5_DISCOVERY_NACOS');
        if (!preg_match('~^http://127[.]0[.]0[.]1:[0-9]+$~', $origin)) {
            throw new RuntimeException('Loopback registry required');
        }
        $url = $origin . '/nacos/v1/ns/instance/list?' . http_build_query(['serviceName' => $name] + $filters);
        $body = file_get_contents($url, false, stream_context_create(['http' => ['timeout' => 3, 'follow_location' => 0]]));
        if ($body === false) {
            throw new RuntimeException('Nacos read failed');
        }
        return (new Response())->withBody(new SwooleStream($body));
    }
}

final class NativeClient extends Client
{
    public function __construct(public NativeInstanceList $instance)
    {
    }
}

final class DiscoveryReader extends NacosDriver
{
    public function __construct()
    {
        $this->config = new Config(['services' => ['drivers' => ['nacos' => ['group_name' => 'HF_TEST']]]]);
        $this->client = new NativeClient(new NativeInstanceList());
    }
}

$nodes = (new DiscoveryReader())->getNodes('', 'checkout', []);
if ($nodes !== [['host' => '127.0.0.1', 'port' => (int) $argv[1], 'weight' => 300]]) {
    throw new RuntimeException('Unexpected instance list');
}
echo "Hyperf NacosDriver read Go service over HTTP v1, weight=300\n";
