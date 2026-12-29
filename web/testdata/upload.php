<?php
declare(strict_types=1);

use Hyperf\Context\RequestContext;
use Hyperf\HttpMessage\Server\Request as ServerRequest;
use Hyperf\HttpMessage\Upload\UploadedFile;
use Hyperf\HttpServer\Request;

require getenv('HYPERF_PHP_HOME') . '/root/vendor/autoload.php';

$path = tempnam(sys_get_temp_dir(), 'hf-php-');
$target = $path . '.moved';
try {
    $size = file_put_contents($path, stream_get_contents(STDIN));
    $upload = new UploadedFile($path, $size, UPLOAD_ERR_OK, '../receipt.png', 'image/png');
    RequestContext::set((new ServerRequest('POST', '/files'))->withUploadedFiles(['file' => $upload]));
    $request = new Request();
    $file = $request->file('file');
    $result = [
        'present' => $request->hasFile('file'),
        'missing' => !$request->hasFile('absent') && $request->file('absent') === null,
        'size' => $file->getSize(),
        'type' => $file->getMimeType(),
        'clientType' => $file->getClientMediaType(),
        'name' => $file->getClientFilename(),
        'data' => $file->getStream()->getContents(),
    ];
    $file->moveTo($target);
    $result['moved'] = $file->isMoved() && !file_exists($path) && file_get_contents($target) === $result['data'];
    $result['closed'] = false;
    try {
        $file->getStream();
    } catch (RuntimeException) {
        $result['closed'] = true;
    }
    echo json_encode($result, JSON_THROW_ON_ERROR), PHP_EOL;
} finally {
    foreach ([$path, $target] as $item) {
        if (is_file($item)) {
            unlink($item);
        }
    }
}
