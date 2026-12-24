<?php
declare(strict_types=1);

use Hyperf\Codec\Packer\JsonPacker;
use Hyperf\Config\Config;
use Hyperf\Context\ApplicationContext;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSource;
use Hyperf\Logger\LoggerFactory;
use Hyperf\Serializer\JsonDeNormalizer;
use Hyperf\Stringable\Stringable;

define('BASE_PATH', __DIR__);
require getenv('HYPERF_PHP_HOME') . '/root/vendor/autoload.php';
$container = ApplicationContext::setContainer(new Container(new DefinitionSource([])));
$config = new Config(['logger' => ['default' => 'main', 'channels' => [
    'main' => ['handlers' => []],
    'audit' => ['handlers' => []],
]]]);
$factory = new LoggerFactory($container, $config);
$orders = $factory->get('orders');
$value = new Stringable(' 订单-A42 ');
Stringable::macro('tagged', function (string $prefix) {
    return $prefix . ':' . $this->trim()->after('-');
});
$serializer = new JsonDeNormalizer();
$packer = new JsonPacker();
$input = ['id' => '9007199254740993', 'amount' => '10.00', 'extra' => null];
echo json_encode([
    'same' => $orders === $factory->get('orders', 'main'),
    'separate' => $orders !== $factory->get('orders', 'audit'),
    'original' => (string) $value,
    'length' => $value->trim()->length(),
    'title' => (string) $value->trim()->before('-'),
    'macro' => $value->tagged('receipt'),
    'camel' => (string) (new Stringable('order_line-item'))->camel(),
    'receipt' => $serializer->denormalize($packer->unpack($packer->pack($input)), 'array'),
    'integer_from_string' => $serializer->denormalize('42', 'int'),
], JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR), PHP_EOL;
