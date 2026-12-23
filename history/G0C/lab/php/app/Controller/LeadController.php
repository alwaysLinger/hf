<?php
declare(strict_types=1);

namespace App\Controller;

use App\Service\LeadStore;
use Hyperf\HttpServer\Annotation\Controller;
use Hyperf\HttpServer\Annotation\GetMapping;
use Hyperf\HttpServer\Annotation\PostMapping;
use Psr\Http\Message\ResponseInterface;
use Throwable;

#[Controller]
final class LeadController extends AbstractController
{
    public function __construct(private LeadStore $store)
    {
    }

    #[GetMapping(path: '/ping')]
    public function ping(): array
    {
        return ['ok' => true];
    }

    #[PostMapping(path: '/submit')]
    public function submit(): array|ResponseInterface
    {
        $body = json_decode((string) $this->request->getBody(), true);
        $tenant = $body['tenant'] ?? null;
        $id = $body['id'] ?? null;
        $fail = $body['fail'] ?? false;
        if (!is_string($tenant) || !is_string($id) || trim($tenant) === '' || trim($id) === ''
            || strlen($tenant) > 128 || strlen($id) > 128 || !is_bool($fail)) {
            return $this->response->json(['error' => 'invalid'])->withStatus(400);
        }
        try {
            $created = $this->store->submit($tenant, $id, $fail);
            return ['tenant' => $tenant, 'id' => $id, 'created' => $created];
        } catch (Throwable $e) {
            if (!$fail) {
                error_log((string) $e);
            }
            return $this->response->json(['error' => 'write failed'])->withStatus(500);
        }
    }

    #[PostMapping(path: '/consume')]
    public function consume(): array|ResponseInterface
    {
        try {
            return ['handled' => $this->store->consume()];
        } catch (Throwable $e) {
            error_log((string) $e);
            return $this->response->json(['error' => 'consume failed'])->withStatus(500);
        }
    }
}
